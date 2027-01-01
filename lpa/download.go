package lpa

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/driver"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v2 "github.com/damonto/euicc-go/sgp22/v2"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type DownloadStage string

const (
	DownloadStageAuthenticateClient DownloadStage = "Authenticating client"
	DownloadStagePrepareDownload    DownloadStage = "Preparing download"
	DownloadStageInstall            DownloadStage = "Installing"
)

type DownloadOptions struct {
	RPM        *RPMOptions
	Device     DeviceInfo
	OnProgress func(DownloadStage)
	// Confirm lets the application decide whether to continue after receiving profile metadata.
	// Returning nil confirms the displayed metadata. A missing callback postpones the operation.
	// The boolean reports whether the RAT requests additional user consent.
	// Return ErrRejected or ErrPostponed to send the corresponding cancellation reason.
	Confirm func(ctx context.Context, profile *sgp22.ProfileInfo, consentRequired bool) error
	// GetConfirmationCode supplies the operator credential when the protocol requires it.
	GetConfirmationCode func(context.Context) (string, error)
}

type DeviceInfo struct {
	// Supply the 8-digit TAC, or the full 15-digit IMEI (which includes TAC).
	TAC          string
	IMEI         string
	Capabilities sgp22.DeviceCapabilities
	TestMode     bool
}

func (d DeviceInfo) identifier(version Version) ([]byte, error) {
	if d.IMEI != "" {
		if d.TAC != "" && (len(d.TAC) != 8 || !strings.HasPrefix(d.IMEI, d.TAC)) {
			return nil, errors.New("TAC and IMEI disagree")
		}
		if version == V2 {
			return sgp22v2.NewIMEI(d.IMEI)
		}
		return sgp22v3.NewIMEI(d.IMEI)
	}
	return sgp22.NewTAC(d.TAC)
}

func (o *DownloadOptions) progress(ctx context.Context, stage DownloadStage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.OnProgress != nil {
		o.OnProgress(stage)
	}
	return ctx.Err()
}

func (c *Client) defaultActivationCode(ctx context.Context) (*ActivationCode, error) {
	config, err := c.EUICCConfiguredAddresses(ctx)
	if err != nil {
		return nil, err
	}
	if config.DefaultSMDPAddress == "" {
		return nil, errors.New("no default SM-DP+ configured on card")
	}
	return &ActivationCode{
		SMDP:        &url.URL{Scheme: "https", Host: config.DefaultSMDPAddress},
		CIIndicator: strings.ToUpper(hex.EncodeToString(config.AllowedCIPKID)),
	}, nil
}

// DownloadProfile returns the signed card outcome even if its delivery fails.
// A nil activation code selects the default SM-DP+ and allowed CI from the card.
// Retry pending notifications with SendNotifications.
func (c *Client) DownloadProfile(ctx context.Context, ac *ActivationCode, opts *DownloadOptions) (*ProfileResult, error) {
	if opts == nil {
		return nil, errors.New("download options required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source := uint64(1) // activationCode
	if ac == nil {
		var err error
		ac, err = c.defaultActivationCode(ctx)
		if err != nil {
			return nil, err
		}
		source = 0 // none
	}
	if _, err := ac.MarshalText(); err != nil {
		return nil, err
	}
	if ac.DeleteNotificationForDC != nil && c.version != V3 {
		return nil, ErrV3Required
	}
	address := *ac.SMDP
	oid, matchingID, codeRequired := ac.OID, ac.MatchingID, ac.ConfirmationCodeRequired
	if err := opts.progress(ctx, DownloadStageAuthenticateClient); err != nil {
		return nil, err
	}
	req, err := c.authenticationRequest(ctx, &address, oid, matchingID, opts.Device, ac.CIIndicator)
	if err != nil {
		return nil, err
	}
	if ac.DeleteNotificationForDC != nil {
		req.DeleteNotificationForDC = new(bertlv.TLV)
		if err := req.DeleteNotificationForDC.UnmarshalBinary(ac.DeleteNotificationForDC); err != nil {
			return nil, err
		}
	}
	req.MatchingIDSource = bertlv.NewValue(bertlv.ContextSpecific.Primitive(source), nil)
	session, err := req.authenticate(ctx)
	if err != nil {
		return nil, err
	}
	download, ok := session.operation.(downloadAuthorization)
	if !ok {
		return nil, session.cancel(ctx, sgp22v3.CancelSessionReasonSessionAborted, errors.New("unexpected authenticateClient response for profile download"))
	}
	return session.completeManagedDownload(ctx, opts, download, codeRequired)
}

var (
	ErrNotificationPending = errors.New("notification pending")
	ErrRejected            = errors.New("download rejected")
	ErrPostponed           = errors.New("download postponed")
)

func (session rspSession) completeDownload(ctx context.Context, opts *DownloadOptions, download downloadAuthorization, codeRequired bool) (*ProfileResult, error) {
	prepare := &prepareDownloadRequest{
		TransactionID: session.id, ConfirmationCodeRequired: codeRequired,
		ProfileMetadata: download.metadata, Certificate: download.certificate,
		Signed2: download.signed, Signature2: download.signature,
	}
	if err := session.prepareRequest(ctx, opts, prepare); err != nil {
		return nil, err
	}
	if err := opts.progress(ctx, DownloadStagePrepareDownload); err != nil {
		return nil, session.cancel(ctx, downloadCancelReason(err), err)
	}
	pkg, err := session.fetchBoundProfilePackage(ctx, prepare)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, session.cancel(ctx, downloadCancelReason(err), err)
	}
	if errors.Is(err, errBPPTransactionMismatch) {
		return nil, session.cancel(ctx, sgp22.CancelSessionReasonUndefined, err)
	}
	if err != nil {
		return nil, err
	}
	if err := session.verifyMetadata(ctx, download.metadata, pkg); err != nil {
		return nil, err
	}
	if err := opts.progress(ctx, DownloadStageInstall); err != nil {
		return nil, session.cancel(ctx, downloadCancelReason(err), err)
	}
	receipt, installErr := session.client.install(ctx, pkg)
	if receipt == nil {
		if errors.Is(installErr, ErrStateUncertain) {
			return nil, installErr
		}
		if errors.Is(installErr, context.Canceled) || errors.Is(installErr, context.DeadlineExceeded) {
			return nil, session.cancel(ctx, downloadCancelReason(installErr), installErr)
		}
		return nil, session.cancel(ctx, sgp22.CancelSessionReasonLoadBppExecutionError, installErr)
	}
	result := &ProfileResult{Installation: receipt, RPMRequested: download.pendingRPMCI != ""}
	if !bytes.Equal(session.id, receipt.TransactionID) || !strings.EqualFold(receipt.Notification.Address, session.address.Host) {
		return result, &OperationError{Execution: errors.Join(ErrStateUncertain, errors.New("installation result does not match the transaction or recipient"))}
	}
	result.Installed = installErr == nil
	// A signed PIR is final, including when its payload reports an install error.
	failures := OperationError{Execution: installErr}
	if err := session.client.deliverNotifications(ctx, &sgp22.PendingNotification{Notification: receipt.Notification, PendingNotification: receipt.SignedResult}); err != nil {
		failures.Notification = err
	}
	return result, failures.err()
}

func metadataReason(err error) sgp22.CancelSessionReason {
	if errors.Is(err, sgp22.ErrPolicyNotAllowed) {
		return sgp22.CancelSessionReasonPPRNotAllowed
	}
	return sgp22.CancelSessionReasonMetadataMismatch
}

func (session rspSession) verifyMetadata(ctx context.Context, original, bpp *bertlv.TLV) error {
	meta, err := sgp22.BoundMetadata(bpp)
	if err != nil {
		return session.cancel(ctx, sgp22.CancelSessionReasonLoadBppExecutionError, err)
	}
	signedID := bpp.Select(bertlv.ContextSpecific.Constructed(35), bertlv.ContextSpecific.Primitive(0))
	if signedID == nil || !bytes.Equal(signedID.Value, session.id) {
		return session.cancel(ctx, sgp22.CancelSessionReasonLoadBppExecutionError, errors.New("BPP secure channel transaction ID mismatch"))
	}
	var bound sgp22v3.ProfileInfo
	if err := bound.UnmarshalBERTLV(meta); err != nil {
		return session.cancel(ctx, metadataReason(err), err)
	}

	// Compare the original metadata. Confirm receives a separate copy.
	var shown sgp22v3.ProfileInfo
	if err := shown.UnmarshalBERTLV(original); err != nil {
		return session.cancel(ctx, metadataReason(err), err)
	}
	if !reflect.DeepEqual(original.Find(bertlv.ContextSpecific.Constructed(29)), meta.Find(bertlv.ContextSpecific.Constructed(29))) {
		return session.cancel(ctx, sgp22.CancelSessionReasonMetadataMismatch, errors.New("bound enterprise configuration changed"))
	}
	if bound.ProfilePolicyRules != shown.ProfilePolicyRules {
		return session.cancel(ctx, sgp22.CancelSessionReasonPPRNotAllowed, sgp22.ErrPolicyNotAllowed)
	}
	if shown.ProfileName != bound.ProfileName || shown.ServiceProviderName != bound.ServiceProviderName ||
		shown.ProfileClass != bound.ProfileClass || !bytes.Equal(shown.ICCID, bound.ICCID) ||
		shown.IconType != bound.IconType || !bytes.Equal(shown.Icon, bound.Icon) ||
		!reflect.DeepEqual(shown.ProfileOwner, bound.ProfileOwner) ||
		meta.First(bertlv.ContextSpecific.Constructed(28)) != nil ||
		!reflect.DeepEqual(shown.V3.ServiceProviderMessage, bound.V3.ServiceProviderMessage) {
		return session.cancel(ctx, sgp22.CancelSessionReasonMetadataMismatch, errors.New("bound profile metadata changed"))
	}
	return nil
}

func downloadCancelReason(err error) sgp22.CancelSessionReason {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return sgp22.CancelSessionReasonTimeout
	case errors.Is(err, ErrRejected):
		return sgp22.CancelSessionReasonEndUserRejection
	case errors.Is(err, ErrPostponed), errors.Is(err, context.Canceled):
		return sgp22.CancelSessionReasonPostponed
	default:
		return sgp22.CancelSessionReasonUndefined
	}
}

func (c *Client) install(ctx context.Context, bpp *bertlv.TLV) (*sgp22.LoadBoundProfilePackageResponse, error) {
	segments, err := sgp22.SegmentedBoundProfilePackage(bpp)
	if err != nil {
		return nil, err
	}
	var resultData []byte
	for index, segment := range segments {
		if err = ctx.Err(); err == nil {
			resultData, err = c.APDU.TransmitRaw(ctx, segment)
		} else if index == 0 {
			return nil, errors.Join(driver.ErrCommandNotSent, err)
		}
		if err != nil {
			if index == 0 {
				return nil, cardWriteError(err)
			}
			return nil, errors.Join(ErrStateUncertain, err)
		}
		if len(resultData) > 0 {
			break
		}
	}
	var wire bertlv.TLV
	if err := wire.UnmarshalBinary(resultData); err != nil {
		return nil, errors.Join(ErrStateUncertain, err)
	}
	maxEvent := sgp22.NotificationEventDelete
	if c.version == V3 {
		maxEvent = sgp22.NotificationEventRPMResult
	}
	var result sgp22.LoadBoundProfilePackageResponse
	if err := result.Decode(&wire, maxEvent); err != nil {
		return nil, errors.Join(ErrStateUncertain, err)
	}
	return &result, result.Valid()
}

// ErrFollowupRPM indicates the profile was installed and its receipt delivered
// before the pending RPM session failed.
var ErrFollowupRPM = errors.New("post-installation RPM failed")

func (session rspSession) completeManagedDownload(ctx context.Context, opts *DownloadOptions, download downloadAuthorization, codeRequired bool) (*ProfileResult, error) {
	result, err := session.completeDownload(ctx, opts, download, codeRequired)
	if err != nil || !result.RPMRequested || opts.RPM == nil {
		return result, err
	}
	result.RPM, err = session.client.RunRPM(ctx, &ActivationCode{SMDP: session.address, CIIndicator: download.pendingRPMCI}, opts.Device, *opts.RPM)
	if err != nil {
		failures := operationErrors(err)
		if failures.Execution != nil {
			failures.FollowupRPM = failures.Execution
			failures.Execution = nil
		} else {
			failures.Notification = fmt.Errorf("%w: %w", ErrFollowupRPM, failures.Notification)
		}
		return result, failures.err()
	}
	return result, nil
}
