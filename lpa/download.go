package lpa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"time"

	"github.com/damonto/euicc-go/bertlv"
	sgp22 "github.com/damonto/euicc-go/v2"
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
	// Omitting the callback or returning nil continues the download.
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
}

func (d DeviceInfo) identifier() (sgp22.IMEI, error) {
	if d.IMEI != "" {
		if d.TAC != "" && (len(d.TAC) != 8 || !strings.HasPrefix(d.IMEI, d.TAC)) {
			return nil, errors.New("TAC and IMEI disagree")
		}
		return sgp22.NewIMEI(d.IMEI)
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
// Retry pending notifications with SendNotifications.
func (c Client) DownloadProfile(ctx context.Context, ac *ActivationCode, opts *DownloadOptions) (*sgp22.LoadBoundProfilePackageResponse, error) {
	if opts == nil {
		return nil, errors.New("download options required")
	}
	if ac == nil {
		return nil, errors.New("activation code required")
	}
	if _, err := ac.MarshalText(); err != nil {
		return nil, err
	}
	address := *ac.SMDP
	oid, matchingID, codeRequired := ac.OID, ac.MatchingID, ac.ConfirmationCodeRequired
	if err := opts.progress(ctx, DownloadStageAuthenticateClient); err != nil {
		return nil, err
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	req, err := c.authenticationRequest(&address, oid, matchingID, opts.Device)
	if err != nil {
		return nil, err
	}
	resp, err := c.AuthenticateClient(&address, req)
	if err != nil {
		return nil, err
	}
	return c.completeDownload(ctx, &address, opts, resp, codeRequired)
}

func (c *Client) authenticationRequest(address *url.URL, oid, matching string, device DeviceInfo) (*sgp22.AuthenticateServerRequest, error) {
	id, err := device.identifier()
	if err != nil {
		return nil, err
	}
	init, err := c.initiateAuthentication(address, oid)
	if err != nil {
		return nil, err
	}
	req := init.CardRequest()
	req.IMEI = id
	req.MatchingID = []byte(matching)
	req.Capabilities = device.Capabilities
	return req, nil
}

var (
	ErrNotificationPending = errors.New("installation notification pending")
	ErrRejected            = errors.New("download rejected")
	ErrPostponed           = errors.New("download postponed")
)

type downloadSession struct {
	client  *Client
	address *url.URL
	id      []byte
}

func (c *Client) completeDownload(ctx context.Context, address *url.URL, opts *DownloadOptions, resp *sgp22.ES9AuthenticateClientResponse, codeRequired bool) (*sgp22.LoadBoundProfilePackageResponse, error) {
	session := downloadSession{client: c, address: address, id: resp.TransactionID}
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
		return nil, session.cancel(sgp22.CancelSessionReasonLoadBppExecutionError, installErr)
	}
	if !bytes.Equal(session.id, result.TransactionID) || !strings.EqualFold(result.Notification.Address, address.Host) {
		return result, errors.New("installation result does not match the transaction or recipient")
	}
	// A signed PIR is final, including when its payload reports an install error.
	notifyErr := c.deliverNotifications(&sgp22.PendingNotification{Notification: result.Notification, PendingNotification: result.SignedResult})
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

func (session downloadSession) verifyMetadata(original, bpp *bertlv.TLV) error {
	meta, err := sgp22.BoundMetadata(bpp)
	if err != nil {
		return session.cancel(sgp22.CancelSessionReasonLoadBppExecutionError, err)
	}
	signedID := bpp.Select(bertlv.ContextSpecific.Constructed(35), bertlv.ContextSpecific.Primitive(0))
	if signedID == nil || !bytes.Equal(signedID.Value, session.id) {
		return session.cancel(sgp22.CancelSessionReasonLoadBppExecutionError, errors.New("BPP secure channel transaction ID mismatch"))
	}
	var bound sgp22.ProfileInfo
	if err := bound.UnmarshalBERTLV(meta); err != nil {
		return session.cancel(metadataReason(err), err)
	}

	// Compare the original metadata. Confirm receives a separate copy.
	var shown sgp22.ProfileInfo
	if err := shown.UnmarshalBERTLV(original); err != nil {
		return session.cancel(metadataReason(err), err)
	}
	if bound.ProfilePolicyRules != shown.ProfilePolicyRules {
		return session.cancel(sgp22.CancelSessionReasonPPRNotAllowed, sgp22.ErrPolicyNotAllowed)
	}
	if shown.ProfileName != bound.ProfileName || shown.ServiceProviderName != bound.ServiceProviderName ||
		shown.ProfileClass != bound.ProfileClass || !bytes.Equal(shown.ICCID, bound.ICCID) ||
		shown.IconType != bound.IconType || !bytes.Equal(shown.Icon, bound.Icon) ||
		!reflect.DeepEqual(shown.ProfileOwner, bound.ProfileOwner) {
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

func (c *Client) install(bpp *bertlv.TLV) (*sgp22.LoadBoundProfilePackageResponse, error) {
	segments, err := sgp22.SegmentedBoundProfilePackage(bpp)
	if err != nil {
		return nil, err
	}
	var resultData []byte
	for _, segment := range segments {
		resultData, err = sgp22.InvokeRawAPDU(c.APDU, segment)
		if err != nil {
			return nil, err
		}
		if len(resultData) > 0 {
			break
		}
	}
	var result sgp22.LoadBoundProfilePackageResponse
	if err := result.UnmarshalBinary(resultData); err != nil {
		return nil, err
	}
	return &result, result.Valid()
}

func (session downloadSession) cancel(reason sgp22.CancelSessionReason, cause error) error {
	cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := *session.client
	client.HTTP = client.HTTP.WithContext(cleanup)
	_, cancelErr := client.cancelSession(session.address, session.id, reason)
	if cancelErr != nil {
		return errors.Join(cause, fmt.Errorf("cancel session: %w", cancelErr))
	}
	return cause
}

func (c *Client) cancelSession(address *url.URL, transactionID []byte, reason sgp22.CancelSessionReason) (*sgp22.ES9CancelSessionResponse, error) {
	cancelSessionRequest, err := sgp22.InvokeAPDU(c.APDU, &sgp22.CancelSessionRequest{
		TransactionID: transactionID,
		Reason:        reason,
	})
	if err != nil {
		return nil, err
	}
	return sgp22.InvokeHTTP(c.HTTP, address, cancelSessionRequest)
}
