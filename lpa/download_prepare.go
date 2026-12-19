package lpa

import (
	"bytes"
	"context"
	"errors"

	"github.com/damonto/euicc-go/bertlv"
	sgp22 "github.com/damonto/euicc-go/v2"
)

func (session downloadSession) prepareRequest(ctx context.Context, opts *DownloadOptions, prepare *sgp22.PrepareDownloadRequest) error {
	signedID := prepare.Signed2.First(bertlv.ContextSpecific.Primitive(0))
	if signedID == nil || !bytes.Equal(signedID.Value, session.id) {
		return session.cancel(sgp22.CancelSessionReasonUndefined, errors.New("signed download transaction ID mismatch"))
	}
	var info sgp22.ProfileInfo
	if err := info.UnmarshalBERTLV(prepare.ProfileMetadata.Clone()); err != nil {
		return session.cancel(metadataReason(err), err)
	}
	strong, err := session.client.checkPolicy(&info)
	if errors.Is(err, sgp22.ErrPolicyNotAllowed) {
		return session.cancel(sgp22.CancelSessionReasonPPRNotAllowed, err)
	}
	if err != nil {
		return session.cancel(sgp22.CancelSessionReasonUndefined, err)
	}
	needCode, err := prepare.NeedConfirmationCode()
	if err != nil {
		return session.cancel(sgp22.CancelSessionReasonUndefined, err)
	}
	if err := ctx.Err(); err != nil {
		return session.cancel(downloadCancelReason(err), err)
	}
	if opts.Confirm != nil {
		err := opts.Confirm(ctx, &info, strong)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			return session.cancel(downloadCancelReason(err), err)
		}
	}
	if !needCode {
		return nil
	}
	return session.collectCode(ctx, opts, prepare)
}

func (session downloadSession) collectCode(ctx context.Context, opts *DownloadOptions, prepare *sgp22.PrepareDownloadRequest) error {
	if opts.GetConfirmationCode == nil {
		return session.cancel(sgp22.CancelSessionReasonPostponed, errors.New("confirmation code required"))
	}
	code, err := opts.GetConfirmationCode(ctx)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return session.cancel(downloadCancelReason(err), err)
	}
	if code == "" {
		return session.cancel(sgp22.CancelSessionReasonPostponed, errors.New("confirmation code required"))
	}
	prepare.ConfirmationCode = []byte(code)
	return nil
}

func (c *Client) checkPolicy(info *sgp22.ProfileInfo) (bool, error) {
	p := info.ProfilePolicyRules
	if !p.DisablingNotAllowed && !p.DeletionNotAllowed {
		return false, nil
	}
	if p.DisablingNotAllowed {
		profiles, err := c.ListProfile(sgp22.ProfileClassOperational, nil)
		if err != nil {
			return false, err
		}
		if len(profiles) > 0 {
			return false, sgp22.ErrPolicyNotAllowed
		}
	}
	rat, err := sgp22.InvokeAPDU(c.APDU, &sgp22.GetRATRequest{})
	if err != nil {
		return false, err
	}
	return rat.Authorise(p, info.ProfileOwner)
}
