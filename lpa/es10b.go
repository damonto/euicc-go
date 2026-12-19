package lpa

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"

	"github.com/damonto/euicc-go/bertlv"
	sgp22 "github.com/damonto/euicc-go/v2"
)

func (c *Client) EUICCChallenge() ([]byte, error) {
	euiccChallenge, err := sgp22.InvokeAPDU(c.APDU, new(sgp22.GetEuiccChallengeRequest))
	if err != nil {
		return nil, err
	}
	return euiccChallenge.Challenge, nil
}

// EUICCInfo1 reads the RSP version and CI key identifiers in card preference order.
func (c *Client) EUICCInfo1() (*sgp22.EUICCInfo1, error) {
	var info sgp22.EUICCInfo1
	if err := c.APDU.Transmit(&sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion1}, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// EUICCInfo2 reads the card versions, resources, capabilities and certification information.
func (c *Client) EUICCInfo2() (*sgp22.EUICCInfo2, error) {
	var info sgp22.EUICCInfo2
	if err := c.APDU.Transmit(&sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion2}, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// AuthenticateClient authenticates the server to the eUICC, then sends the card response to the SM-DP+.
//
// See https://aka.pw/sgp22/v2.5#page=195 (Section 5.7.13, ES10b.AuthenticateServer)
func (c *Client) AuthenticateClient(address *url.URL, request *sgp22.AuthenticateServerRequest) (*sgp22.ES9AuthenticateClientResponse, error) {
	response, err := c.authenticate(address, request)
	if err != nil {
		return nil, err
	}
	if response.EventEntries != nil {
		return nil, errors.New("expected SM-DP+ download metadata, received SM-DS events")
	}
	return response, nil
}

func (c *Client) authenticate(address *url.URL, request *sgp22.AuthenticateServerRequest) (*sgp22.ES9AuthenticateClientResponse, error) {
	if err := validateServer(address); err != nil {
		return nil, err
	}
	if request == nil {
		return nil, errors.New("missing authentication request")
	}
	if err := checkIdentity(request, address.Host, ""); err != nil {
		return nil, err
	}
	card, err := sgp22.InvokeAPDU(c.APDU, request)
	if err != nil {
		return nil, err
	}
	resp, err := sgp22.InvokeHTTP(c.HTTP, address, card)
	if err != nil {
		return nil, err
	}
	if err := validateAuthenticationReply(resp, request.TransactionID); err != nil {
		return nil, err
	}
	return resp, nil
}

// The same authenticateClient endpoint returns either an SM-DS event list
// (which may be empty) or SM-DP+ profile download data.
func validateAuthenticationReply(resp *sgp22.ES9AuthenticateClientResponse, id []byte) error {
	if !bytes.Equal(resp.TransactionID, id) {
		return errors.New("authenticateClient transaction ID mismatch")
	}
	if resp.EventEntries != nil {
		if resp.ProfileMetadata != nil || resp.Signed2 != nil || resp.Signature2 != nil || resp.Certificate != nil {
			return errors.New("ambiguous RSP server response")
		}
		for _, entry := range resp.EventEntries {
			if entry == nil || !validFQDN(entry.Address) || entry.EventID == "" {
				return errors.New("invalid SM-DS event")
			}
		}
		return nil
	}
	if !hasTag(resp.ProfileMetadata, bertlv.ContextSpecific.Constructed(37)) {
		return errors.New("invalid profileMetadata")
	}
	if !hasTag(resp.Signed2, bertlv.Universal.Constructed(16)) {
		return errors.New("invalid smdpSigned2")
	}
	if !validSignature(resp.Signature2) {
		return errors.New("invalid smdpSignature2")
	}
	if !hasTag(resp.Certificate, bertlv.Universal.Constructed(16)) {
		return errors.New("invalid smdpCertificate")
	}
	return nil
}

var errBPPTransactionMismatch = errors.New("BPP transaction ID mismatch")

// PrepareDownload prepares the eUICC for a profile download.
//
// See https://aka.pw/sgp22/v2.5#page=184 (Section 5.7.5, ES10b.PrepareDownload)
func (c *Client) PrepareDownload(address *url.URL, request *sgp22.PrepareDownloadRequest) (*sgp22.ES9BoundProfilePackageResponse, error) {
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
// See https://aka.pw/sgp22/v2.5#page=191 (Section 5.7.9, ES10b.ListNotification)
func (c *Client) ListNotification(filters ...sgp22.NotificationEvent) ([]*sgp22.NotificationMetadata, error) {
	var request sgp22.ListNotificationRequest
	if len(filters) > 0 {
		request.Filter = make(map[sgp22.NotificationEvent]bool, len(filters))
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
func (c *Client) RetrieveNotificationList(searchCriteria any) ([]*sgp22.PendingNotification, error) {
	var request sgp22.RetrieveNotificationsListRequest
	var err error
	switch v := searchCriteria.(type) {
	case nil:
	case sgp22.SequenceNumber:
		request.SearchCriteria, err = bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(0), &v)
	case sgp22.NotificationEvent:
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
// See https://aka.pw/sgp22/v2.5#page=193 (Section 5.7.11, ES10b.RemoveNotificationFromList)
func (c *Client) RemoveNotificationFromList(sequenceNumber sgp22.SequenceNumber) error {
	_, err := sgp22.InvokeAPDU(c.APDU, &sgp22.NotificationSentRequest{
		SequenceNumber: sequenceNumber,
	})
	return err
}
