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
	"time"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type DownloadStage string

const (
	DownloadStageAuthenticateClient DownloadStage = "Authenticating client"
	DownloadStagePrepareDownload    DownloadStage = "Preparing download"
	DownloadStageInstall            DownloadStage = "Installing"
)

type DownloadOptions struct {
	Device     DeviceInfo
	OnProgress func(DownloadStage)
	// Confirm lets the application decide whether to continue after receiving profile metadata.
	// Returning nil confirms the displayed metadata. A missing callback postpones the operation.
	// The boolean reports whether the RAT requests additional user consent.
	// Return ErrRejected or ErrPostponed to send the corresponding cancellation reason.
	Confirm func(ctx context.Context, profile *sgp22v3.ProfileInfo, consentRequired bool) error
	// GetConfirmationCode supplies the operator credential when the protocol requires it.
	GetConfirmationCode func(context.Context) (string, error)
}

type DeviceInfo struct {
	// Supply the 8-digit TAC, or the full 15-digit IMEI (which includes TAC).
	TAC          string
	IMEI         string
	Capabilities sgp22v3.DeviceCapabilities
	TestMode     bool
}

func (d DeviceInfo) identifier() (sgp22v3.IMEI, error) {
	if d.IMEI != "" {
		if d.TAC != "" && (len(d.TAC) != 8 || !strings.HasPrefix(d.IMEI, d.TAC)) {
			return nil, errors.New("TAC and IMEI disagree")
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

// DownloadProfile returns the signed card outcome even if its delivery fails.
// A nil activation code selects the default SM-DP+ and allowed CI from the card.
// Retry pending notifications with SendNotifications.
func (c Client) DownloadProfile(ctx context.Context, ac *ActivationCode, opts *DownloadOptions) (*sgp22v3.LoadBoundProfilePackageResponse, error) {
	result, err := c.downloadProfile(ctx, ac, opts, nil)
	if result == nil {
		return nil, err
	}
	return result.Installation, err
}

// DownloadProfileWithRPM also executes packages announced by the signed SM-DP+
// download response. The installation receipt survives a subsequent RPM error.
func (c Client) DownloadProfileWithRPM(ctx context.Context, ac *ActivationCode, opts *DownloadOptions, rpm RPMOptions) (*ManagementEventResult, error) {
	return c.downloadProfile(ctx, ac, opts, &rpm)
}

func (c Client) defaultActivationCode() (*ActivationCode, error) {
	config, err := c.EUICCConfiguredAddresses()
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

func (c Client) downloadProfile(ctx context.Context, ac *ActivationCode, opts *DownloadOptions, rpm *RPMOptions) (*ManagementEventResult, error) {
	if opts == nil {
		return nil, errors.New("download options required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source := uint64(1) // activationCode
	if ac == nil {
		var err error
		ac, err = c.defaultActivationCode()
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
	c.HTTP = c.HTTP.WithContext(ctx)
	req, err := c.authenticationRequest(&address, oid, matchingID, opts.Device, ac.CIIndicator)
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
	resp, err := c.AuthenticateClient(&address, req)
	if err != nil {
		return nil, err
	}
	return c.completeManagedDownload(ctx, &address, opts, resp, codeRequired, rpm)
}

func (c *Client) authenticationRequest(address *url.URL, oid, matching string, device DeviceInfo, ciIndicator string) (*sgp22v3.AuthenticateServerRequest, error) {
	id, err := device.identifier()
	if err != nil {
		return nil, err
	}
	init, err := c.initiateAuthentication(address, oid, ciIndicator)
	if err != nil {
		return nil, err
	}
	req := init.CardRequest()
	req.DeviceTestMode = device.TestMode
	req.IMEI = id
	if matching != "" {
		req.MatchingID = []byte(matching)
	}
	req.Capabilities = device.Capabilities
	return req, nil
}

var (
	ErrNotificationPending = errors.New("installation notification pending")
	ErrRejected            = errors.New("download rejected")
	ErrPostponed           = errors.New("download postponed")
)

type rspSession struct {
	cardCaps, serverCaps sgp22.CapabilityBits
	client               *Client
	address              *url.URL
	id                   []byte
}

func (c *Client) session(address *url.URL, r *sgp22v3.ES9AuthenticateClientResponse) rspSession {
	return rspSession{client: c, address: address, id: r.TransactionID, cardCaps: r.CardCapabilities, serverCaps: r.ServerCapabilities}
}

func (c *Client) completeDownload(ctx context.Context, address *url.URL, opts *DownloadOptions, resp *sgp22v3.ES9AuthenticateClientResponse, codeRequired bool) (*sgp22v3.LoadBoundProfilePackageResponse, error) {
	session := c.session(address, resp)
	prepare := resp.CardRequest()
	prepare.ConfirmationCodeRequired = codeRequired
	if err := session.prepareRequest(ctx, opts, prepare); err != nil {
		return nil, err
	}
	if err := opts.progress(ctx, DownloadStagePrepareDownload); err != nil {
		return nil, session.cancel(downloadCancelReason(err), err)
	}
	pkg, err := c.PrepareDownload(address, prepare)
	if errors.Is(err, errBPPTransactionMismatch) {
		return nil, session.cancel(sgp22.CancelSessionReasonUndefined, err)
	}
	if err != nil {
		return nil, err
	}
	if err := session.verifyMetadata(resp.ProfileMetadata, pkg.BoundProfilePackage); err != nil {
		return nil, err
	}
	if err := opts.progress(ctx, DownloadStageInstall); err != nil {
		return nil, session.cancel(downloadCancelReason(err), err)
	}
	result, installErr := c.install(pkg.BoundProfilePackage)
	if result == nil {
		if errors.Is(installErr, ErrStateUncertain) {
			return nil, installErr
		}
		return nil, session.cancel(sgp22.CancelSessionReasonLoadBppExecutionError, installErr)
	}
	if !bytes.Equal(session.id, result.TransactionID) || !strings.EqualFold(result.Notification.Address, address.Host) {
		return result, errors.New("installation result does not match the transaction or recipient")
	}
	result.RPMPending = resp.Signed2.First(bertlv.Universal.Primitive(5)) != nil
	// A signed PIR is final, including when its payload reports an install error.
	notifyErr := c.deliverNotifications(&sgp22v3.PendingNotification{Notification: result.Notification, PendingNotification: result.SignedResult})
	if notifyErr != nil {
		notifyErr = errors.Join(ErrNotificationPending, notifyErr)
	}
	return result, errors.Join(installErr, notifyErr)
}

func metadataReason(err error) sgp22.CancelSessionReason {
	if errors.Is(err, sgp22.ErrPolicyNotAllowed) {
		return sgp22.CancelSessionReasonPPRNotAllowed
	}
	return sgp22.CancelSessionReasonMetadataMismatch
}

func (session rspSession) verifyMetadata(original, bpp *bertlv.TLV) error {
	meta, err := sgp22.BoundMetadata(bpp)
	if err != nil {
		return session.cancel(sgp22.CancelSessionReasonLoadBppExecutionError, err)
	}
	signedID := bpp.Select(bertlv.ContextSpecific.Constructed(35), bertlv.ContextSpecific.Primitive(0))
	if signedID == nil || !bytes.Equal(signedID.Value, session.id) {
		return session.cancel(sgp22.CancelSessionReasonLoadBppExecutionError, errors.New("BPP secure channel transaction ID mismatch"))
	}
	var bound sgp22v3.ProfileInfo
	if err := bound.UnmarshalBERTLV(meta); err != nil {
		return session.cancel(metadataReason(err), err)
	}

	// Compare the original metadata. Confirm receives a separate copy.
	var shown sgp22v3.ProfileInfo
	if err := shown.UnmarshalBERTLV(original); err != nil {
		return session.cancel(metadataReason(err), err)
	}
	if !reflect.DeepEqual(original.Find(bertlv.ContextSpecific.Constructed(29)), meta.Find(bertlv.ContextSpecific.Constructed(29))) {
		return session.cancel(sgp22.CancelSessionReasonMetadataMismatch, errors.New("bound enterprise configuration changed"))
	}
	if bound.ProfilePolicyRules != shown.ProfilePolicyRules {
		return session.cancel(sgp22.CancelSessionReasonPPRNotAllowed, sgp22.ErrPolicyNotAllowed)
	}
	if shown.ProfileName != bound.ProfileName || shown.ServiceProviderName != bound.ServiceProviderName ||
		shown.ProfileClass != bound.ProfileClass || !bytes.Equal(shown.ICCID, bound.ICCID) ||
		shown.IconType != bound.IconType || !bytes.Equal(shown.Icon, bound.Icon) ||
		!reflect.DeepEqual(shown.ProfileOwner, bound.ProfileOwner) ||
		meta.First(bertlv.ContextSpecific.Constructed(28)) != nil ||
		!reflect.DeepEqual(shown.ServiceProviderMessage, bound.ServiceProviderMessage) {
		return session.cancel(sgp22.CancelSessionReasonMetadataMismatch, errors.New("bound profile metadata changed"))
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

func (c *Client) install(bpp *bertlv.TLV) (*sgp22v3.LoadBoundProfilePackageResponse, error) {
	segments, err := sgp22.SegmentedBoundProfilePackage(bpp)
	if err != nil {
		return nil, err
	}
	var resultData []byte
	for _, segment := range segments {
		resultData, err = c.APDU.TransmitRaw(segment)
		if err != nil {
			return nil, errors.Join(ErrStateUncertain, err)
		}
		if len(resultData) > 0 {
			break
		}
	}
	var result sgp22v3.LoadBoundProfilePackageResponse
	if err := result.UnmarshalBinary(resultData); err != nil {
		return nil, errors.Join(ErrStateUncertain, err)
	}
	return &result, result.Valid()
}

func (session rspSession) cancel(reason sgp22.CancelSessionReason, cause error) error {
	if session.serverCaps == nil && reason != sgp22v3.CancelSessionReasonSessionAborted && reason > sgp22.CancelSessionReasonLoadBppExecutionError {
		reason = sgp22.CancelSessionReasonUndefined
	}
	signed, err := sgp22.InvokeAPDU(session.client.APDU, &sgp22.CancelSessionRequest{TransactionID: session.id, Reason: reason})
	if err != nil {
		return errors.Join(cause, fmt.Errorf("cancel card session: %w", err))
	}
	// §3.0.2 step 3: report sessionAborted only to a server that opted in.
	if reason == sgp22v3.CancelSessionReasonSessionAborted && !session.serverCaps.Has(sgp22v3.ServerCancelForSessionAborted) {
		return cause
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := sgp22.InvokeHTTP(session.client.HTTP.WithContext(cleanup), session.address, signed); err != nil {
		return errors.Join(cause, fmt.Errorf("report cancelled session: %w", err))
	}
	return cause
}
