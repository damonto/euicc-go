package lpa

import (
	"bytes"
	"context"
	"errors"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func (session rspSession) prepareRequest(ctx context.Context, opts *DownloadOptions, prepare *prepareDownloadRequest) error {
	signedID := prepare.Signed2.First(bertlv.ContextSpecific.Primitive(0))
	if signedID == nil || !bytes.Equal(signedID.Value, session.id) {
		return session.cancel(ctx, sgp22.CancelSessionReasonUndefined, errors.New("signed download transaction ID mismatch"))
	}
	enterprise := prepare.ProfileMetadata.First(bertlv.ContextSpecific.Constructed(29))
	if enterprise != nil && !session.cardCaps.Has(sgp22v3.RSPEnterpriseProfiles) {
		return session.cancel(ctx, sgp22v3.CancelSessionReasonEnterpriseProfilesNotSupported, errors.New("card does not support enterprise profiles"))
	}
	if enterprise.First(bertlv.ContextSpecific.Constructed(2)) != nil {
		return session.cancel(ctx, sgp22v3.CancelSessionReasonEnterpriseRulesNotAllowed, errors.New("enterprise rules require an enterprise-capable device"))
	}
	if prepare.ProfileMetadata.First(bertlv.ContextSpecific.Constructed(28)) != nil {
		return session.cancel(ctx, sgp22v3.CancelSessionReasonLPRNotSupported, errors.New("profile requires LPA proxy"))
	}
	// The user must see optional consent metadata even with v2 authentication.
	var info sgp22v3.ProfileInfo
	if err := info.UnmarshalBERTLV(prepare.ProfileMetadata.Clone()); err != nil {
		return session.cancel(ctx, metadataReason(err), err)
	}
	if info.ProfileName == "" || info.ServiceProviderName == "" {
		reason := sgp22.CancelSessionReasonUndefined
		if session.cardCaps.Has(sgp22v3.RSPCancelForEmptyNames) && session.serverCaps.Has(sgp22v3.ServerCancelForEmptyNames) {
			reason = sgp22v3.CancelSessionReasonEmptyProfileOrSPName
		}
		return session.cancel(ctx, reason, errors.New("empty profile or service provider name"))
	}
	strong, err := session.client.checkPolicy(ctx, &info.ProfileInfo)
	if errors.Is(err, sgp22.ErrPolicyNotAllowed) {
		return session.cancel(ctx, sgp22.CancelSessionReasonPPRNotAllowed, err)
	}
	if err != nil {
		return session.cancel(ctx, sgp22.CancelSessionReasonUndefined, err)
	}
	needCode, err := prepare.NeedConfirmationCode()
	if err != nil {
		return session.cancel(ctx, sgp22.CancelSessionReasonUndefined, err)
	}
	if err := ctx.Err(); err != nil {
		return session.cancel(ctx, downloadCancelReason(err), err)
	}
	if opts.Confirm == nil {
		return session.cancel(ctx, sgp22.CancelSessionReasonPostponed, errors.New("download confirmation required"))
	}
	err = opts.Confirm(ctx, &info.ProfileInfo, strong)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return session.cancel(ctx, downloadCancelReason(err), err)
	}
	if !needCode {
		return nil
	}
	return session.collectCode(ctx, opts.GetConfirmationCode, prepare)
}

func (session rspSession) collectCode(ctx context.Context, getCode func(context.Context) (string, error), prepare *prepareDownloadRequest) error {
	if getCode == nil {
		return session.cancel(ctx, sgp22.CancelSessionReasonPostponed, errors.New("confirmation code required"))
	}
	code, err := getCode(ctx)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return session.cancel(ctx, downloadCancelReason(err), err)
	}
	if code == "" {
		return session.cancel(ctx, sgp22.CancelSessionReasonPostponed, errors.New("confirmation code required"))
	}
	prepare.ConfirmationCode = []byte(code)
	return nil
}

func (c *Client) checkPolicy(ctx context.Context, info *sgp22.ProfileInfo) (bool, error) {
	p := info.ProfilePolicyRules
	if !p.DisablingNotAllowed && !p.DeletionNotAllowed {
		return false, nil
	}
	if p.DisablingNotAllowed {
		profiles, err := c.ListProfile(ctx, sgp22.ProfileClassOperational, nil)
		if err != nil {
			return false, err
		}
		if len(profiles) > 0 {
			return false, sgp22.ErrPolicyNotAllowed
		}
	}
	rat, err := sgp22.InvokeAPDU(ctx, c.APDU, &sgp22.GetRATRequest{})
	if err != nil {
		return false, err
	}
	return rat.Authorise(p, info.ProfileOwner)
}
