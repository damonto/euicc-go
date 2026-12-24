package lpa

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func (c *Client) EUICCChallenge() ([]byte, error) {
	euiccChallenge, err := sgp22.InvokeAPDU(c.APDU, new(sgp22.GetEuiccChallengeRequest))
	if err != nil {
		return nil, err
	}
	return euiccChallenge.Challenge, nil
}

// EUICCInfo1 reads the RSP version and CI key identifiers in card preference order.
func (c *Client) EUICCInfo1() (*sgp22v3.EUICCInfo1, error) {
	var info sgp22v3.EUICCInfo1
	if err := c.APDU.Transmit(&sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion1}, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// EUICCInfo2 reads the card versions, resources, capabilities and certification information.
func (c *Client) EUICCInfo2() (*sgp22v3.EUICCInfo2, error) {
	var info sgp22v3.EUICCInfo2
	if err := c.APDU.Transmit(&sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion2}, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// AuthenticateClient authenticates the server to the eUICC, then sends the card response to the SM-DP+.
//
// See SGP.22 v3.1 §5.7.13, ES10b.AuthenticateServer.
func (c *Client) AuthenticateClient(address *url.URL, request *sgp22v3.AuthenticateServerRequest) (*sgp22v3.ES9AuthenticateClientResponse, error) {
	response, err := c.authenticate(address, request)
	if err != nil {
		return nil, err
	}
	if response.Kind != sgp22v3.AuthenticationDownload {
		return nil, c.session(address, response).cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("unexpected authenticateClient response for profile download"))
	}
	return response, nil
}

func (c *Client) authenticate(address *url.URL, request *sgp22v3.AuthenticateServerRequest) (*sgp22v3.ES9AuthenticateClientResponse, error) {
	if err := validateServer(address); err != nil {
		return nil, err
	}
	if request == nil {
		return nil, errors.New("missing authentication request")
	}
	if err := checkIdentity(request, address.Host, ""); err != nil {
		return nil, err
	}
	legacySession := request.LegacyCard || request.Signed1.First(bertlv.ContextSpecific.Constructed(5)) == nil
	if legacySession && (request.ContextKind != 0 || request.Operation > 1 || len(request.ICCID) != 0 || request.DeleteNotificationForDC != nil || request.TargetEID != nil || request.TargetTAC != nil) {
		return nil, errors.New("requested operation requires a v3 authentication session")
	}
	if request.CardCapabilities != nil {
		if request.ContextKind != 0 && !request.CardCapabilities.Has(sgp22v3.RSPDeviceChange) {
			return nil, errors.New("card does not support device change")
		}
		if request.ContextKind == 0 && request.Operation > 1 && !request.CardCapabilities.Has(sgp22v3.RSPCommonAuthenticationV3) {
			return nil, errors.New("card does not support v3 operation context")
		}
		if request.Operation == 2 && !request.CardCapabilities.Has(sgp22.RSPRemoteProfileManagement) {
			return nil, errors.New("card does not support RPM")
		}
	}
	if legacySession || request.CardCapabilities != nil && !request.CardCapabilities.Has(sgp22v3.RSPCommonAuthenticationV3) {
		ordinary := *request
		ordinary.MatchingIDSource = nil
		request = &ordinary
	}
	card, err := sgp22.InvokeAPDU(c.APDU, request)
	if err != nil {
		return nil, err
	}
	session := rspSession{client: c, address: address, id: request.TransactionID, legacyCard: request.LegacyCard, cardCaps: request.CardCapabilities}
	if caps := request.Signed1.First(bertlv.ContextSpecific.Primitive(6)); caps != nil {
		if err := caps.UnmarshalValue(&session.serverCaps); err != nil {
			return nil, err
		}
	}
	resp, err := sgp22.InvokeHTTP(c.HTTP, address, card)
	if err != nil {
		return nil, session.cancel(sgp22v3.CancelSessionReasonSessionAborted, err)
	}
	if err := session.validateReply(request, resp, legacySession); err != nil {
		return nil, session.cancel(sgp22v3.CancelSessionReasonSessionAborted, err)
	}
	if resp.Kind == sgp22v3.AuthenticationEvents {
		if _, err := sgp22.InvokeAPDU(c.APDU, &sgp22v3.VerifySmdsResponseRequest{Signed2: resp.SMDSSigned2, Signature2: resp.SMDSSignature2}); err != nil {
			return nil, err
		}
		entries, err := sgp22v3.DecodeEventList(resp.SMDSSigned2)
		if err != nil {
			return nil, err
		}
		source, err := certificateOID(request.Certificate)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !validFQDN(entry.Address) {
				return nil, errors.New("invalid signed SM-DS address")
			}
			entry.SourceOID = source
		}
		resp.EventEntries = entries
	}
	resp.ServerCapabilities = session.serverCaps
	resp.CardCapabilities = session.cardCaps
	return resp, nil
}

// Validate the signed response choice against the operation and capabilities
// before presenting metadata or sending another command to the card.
func (session rspSession) validateReply(request *sgp22v3.AuthenticateServerRequest, resp *sgp22v3.ES9AuthenticateClientResponse, legacy bool) error {
	if err := validateAuthenticationReply(resp, session.id); err != nil {
		return err
	}
	pendingRPM := resp.Signed2.First(bertlv.Universal.Primitive(5)) != nil
	if legacy && (resp.Kind != sgp22v3.AuthenticationDownload || pendingRPM) {
		return errors.New("unexpected v3 operation in a legacy download session")
	}
	if (pendingRPM || resp.Kind == sgp22v3.AuthenticationRPM) && session.cardCaps != nil && !session.cardCaps.Has(sgp22.RSPRemoteProfileManagement) {
		return errors.New("card does not support RPM")
	}
	if resp.ServiceProviderMessageForDC != nil && (request.ContextKind != 1 || resp.Kind != sgp22v3.AuthenticationDeviceChange) {
		return errors.New("unexpected device change message")
	}
	if pendingRPM || resp.Signed3.First(bertlv.ContextSpecific.Primitive(2)) != nil {
		key, err := serverAuthorityKeyID(request)
		if err != nil {
			return err
		}
		resp.PendingRPMCI = strings.ToUpper(hex.EncodeToString(key))
	}
	if resp.Kind == sgp22v3.AuthenticationEvents {
		if !session.serverCaps.Has(sgp22v3.ServerEventListSigning) {
			return errors.New("SM-DS did not advertise event list signing")
		}
		if session.cardCaps != nil && !session.cardCaps.Has(sgp22v3.RSPSignedSMDSResponse) {
			return errors.New("card does not support signed SM-DS verification")
		}
	}
	return nil
}

// The common endpoint returns one signed, transaction-bound operation.
func validateAuthenticationReply(resp *sgp22v3.ES9AuthenticateClientResponse, id []byte) error {
	if !bytes.Equal(resp.TransactionID, id) {
		return errors.New("authenticateClient transaction ID mismatch")
	}
	if resp.EventEntries != nil {
		return errors.New("unsigned SM-DS response")
	}
	type choice struct {
		kind              sgp22v3.AuthenticationResultKind
		signed, signature *bertlv.TLV
	}
	selected := choice{}
	for _, v := range []choice{
		{sgp22v3.AuthenticationDownload, resp.Signed2, resp.Signature2},
		{sgp22v3.AuthenticationEvents, resp.SMDSSigned2, resp.SMDSSignature2},
		{sgp22v3.AuthenticationRPM, resp.Signed3, resp.Signature3},
		{sgp22v3.AuthenticationDeviceChange, resp.Signed4, resp.Signature4},
		{sgp22v3.AuthenticationWaiting, resp.Signed6, resp.Signature6},
	} {
		if v.signed == nil && v.signature == nil {
			continue
		}
		if selected.kind != 0 || !hasTag(v.signed, bertlv.Universal.Constructed(16)) || !validSignature(v.signature) {
			return errors.New("ambiguous or incomplete authenticateClient response")
		}
		signedID := v.signed.Find(bertlv.ContextSpecific.Primitive(0))
		if len(signedID) != 1 || !bytes.Equal(signedID[0].Value, id) {
			return errors.New("signed authenticateClient transaction ID mismatch")
		}
		selected = v
	}
	if selected.kind == 0 {
		return errors.New("missing authenticateClient result")
	}
	resp.Kind = selected.kind
	if resp.Kind != sgp22v3.AuthenticationDownload {
		if resp.ProfileMetadata != nil || resp.Certificate != nil {
			return errors.New("unexpected profile metadata in authenticateClient response")
		}
		return nil
	}
	if pending := resp.Signed2.Find(bertlv.Universal.Primitive(5)); len(pending) > 1 || len(pending) == 1 && len(pending[0].Value) != 0 {
		return errors.New("invalid signed rpmPending flag")
	}
	if !hasTag(resp.ProfileMetadata, bertlv.ContextSpecific.Constructed(37)) {
		return errors.New("invalid profileMetadata")
	}
	if !hasTag(resp.Certificate, bertlv.Universal.Constructed(16)) {
		return errors.New("invalid smdpCertificate")
	}
	return nil
}

var errBPPTransactionMismatch = errors.New("BPP transaction ID mismatch")

// PrepareDownload prepares the eUICC for a profile download.
//
// See SGP.22 v3.1 §5.7.5, ES10b.PrepareDownload.
func (c *Client) PrepareDownload(address *url.URL, request *sgp22v3.PrepareDownloadRequest) (*sgp22v3.ES9BoundProfilePackageResponse, error) {
	if err := validateServer(address); err != nil {
		return nil, err
	}
	if request == nil {
		return nil, errors.New("missing download request")
	}
	boundProfilePackageRequest, err := sgp22.InvokeAPDU(c.APDU, request)
	if err != nil {
		return nil, err
	}
	pkg, err := sgp22.InvokeHTTP(c.HTTP, address, boundProfilePackageRequest)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(pkg.TransactionID, request.TransactionID) {
		return nil, errBPPTransactionMismatch
	}
	return pkg, nil
}

// ListNotification retrieves a list of notifications from the eUICC.
//
// See SGP.22 v3.1 §5.7.9, ES10b.ListNotification.
func (c *Client) ListNotification(filters ...sgp22v3.NotificationEvent) ([]*sgp22v3.NotificationMetadata, error) {
	var request sgp22v3.ListNotificationRequest
	if len(filters) > 0 {
		request.Filter = make(map[sgp22v3.NotificationEvent]bool, len(filters))
		for _, event := range filters {
			request.Filter[event] = true
		}
	}
	response, err := sgp22.InvokeAPDU(c.APDU, &request)
	if err != nil {
		return nil, err
	}
	return response.NotificationList, nil
}

// RetrieveNotificationList retrieves a list of notifications from the eUICC.
//
// Search Criteria:
// - [sgp22.SequenceNumber]: The sequence number of the notification.
// - [sgp22.NotificationEvent]: The event type of the notification.
func (c *Client) RetrieveNotificationList(searchCriteria any) ([]*sgp22v3.PendingNotification, error) {
	var request sgp22v3.RetrieveNotificationsListRequest
	var err error
	switch v := searchCriteria.(type) {
	case nil:
	case sgp22.SequenceNumber:
		request.SearchCriteria, err = bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(0), &v)
	case sgp22v3.NotificationEvent:
		request.SearchCriteria, err = bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(1), &v)
	default:
		return nil, errors.New("searchCriteria must be of type sgp22.SequenceNumber or sgp22.NotificationEvent")
	}
	if err != nil {
		return nil, fmt.Errorf("marshal notification search criteria: %w", err)
	}
	response, err := sgp22.InvokeAPDU(c.APDU, &request)
	if err != nil {
		return nil, err
	}
	return response.NotificationList, nil
}

// RemoveNotificationFromList removes a notification from the eUICC's notification list.
//
// See SGP.22 v3.1 §5.7.11, ES10b.RemoveNotificationFromList.
func (c *Client) RemoveNotificationFromList(sequenceNumber sgp22.SequenceNumber) error {
	_, err := sgp22.InvokeAPDU(c.APDU, &sgp22.NotificationSentRequest{
		SequenceNumber: sequenceNumber,
	})
	return err
}
