package lpa

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func (c *Client) EUICCChallenge(ctx context.Context) ([]byte, error) {
	euiccChallenge, err := sgp22.InvokeAPDU(ctx, c.APDU, new(sgp22.GetEuiccChallengeRequest))
	if err != nil {
		return nil, err
	}
	return euiccChallenge.Challenge, nil
}

// EUICCInfo1 reads the RSP version and CI key identifiers in card preference order.
func (c *Client) EUICCInfo1(ctx context.Context) (*sgp22.EUICCInfo1, error) {
	var info sgp22v3.EUICCInfo1
	if err := c.APDU.Transmit(ctx, &sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion1}, &info); err != nil {
		return nil, err
	}
	return (*sgp22.EUICCInfo1)(&info), nil
}

// EUICCInfo2 reads the card versions, resources, capabilities and certification information.
func (c *Client) EUICCInfo2(ctx context.Context) (*sgp22.EUICCInfo2, error) {
	var info sgp22v3.EUICCInfo2
	if err := c.APDU.Transmit(ctx, &sgp22.GetEuiccInfoRequest{Version: sgp22.EuiccInfoVersion2}, &info); err != nil {
		return nil, err
	}
	return (*sgp22.EUICCInfo2)(&info), nil
}

// Some cards supply capabilities only in EUICCInfo2. The source of these
// bits is independent of the client's configured authentication version.
func (c *Client) cardCapabilities(ctx context.Context, info *sgp22.EUICCInfo1) (sgp22.CapabilityBits, error) {
	if info.RSPCapabilities != nil {
		return info.RSPCapabilities, nil
	}
	if info.LowestSVN.Major != 2 || info.HighestSVN != nil || info.SigningKeyIDsV3 != nil {
		return nil, errors.New("inconsistent eUICC version and capabilities")
	}
	info2, err := c.EUICCInfo2(ctx)
	if err != nil {
		return nil, err
	}
	if info2.LowestSVN != info.LowestSVN || info2.RSPCapabilities.Has(sgp22v3.RSPCapabilitiesInInfo1) {
		return nil, errors.New("inconsistent EUICCInfo1 and EUICCInfo2")
	}
	return info2.RSPCapabilities, nil
}

var errBPPTransactionMismatch = errors.New("BPP transaction ID mismatch")

type prepareDownloadRequest = sgp22.PrepareDownloadRequest[sgp22.LoadBoundProfilePackageResponse]

func (session rspSession) fetchBoundProfilePackage(ctx context.Context, request *prepareDownloadRequest) (*bertlv.TLV, error) {
	pkgRequest, err := sgp22.InvokeAPDU(ctx, session.client.APDU, request)
	if err != nil {
		return nil, err
	}
	pkg, err := sgp22.InvokeHTTP(ctx, session.client.HTTP, session.address, pkgRequest)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(pkg.TransactionID, session.id) {
		return nil, errBPPTransactionMismatch
	}
	return pkg.BoundProfilePackage, nil
}

// ListNotification retrieves a list of notifications from the eUICC.
//
// See SGP.22 v3.1 §5.7.9, ES10b.ListNotification.
func (c *Client) ListNotification(ctx context.Context, filters ...sgp22.NotificationEvent) ([]*sgp22.NotificationMetadata, error) {
	// Both editions encode the common filters identically. Use the full
	// decoder so old queue entries remain readable after switching editions.
	request := sgp22v3.ListNotificationRequest{Filter: make(map[sgp22v3.NotificationEvent]bool, len(filters))}
	for _, event := range filters {
		if err := c.validateNotificationEvent(event); err != nil {
			return nil, err
		}
		request.Filter[sgp22v3.NotificationEvent(event)] = true
	}
	response, err := sgp22.InvokeAPDU(ctx, c.APDU, &request)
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
func (c *Client) RetrieveNotificationList(ctx context.Context, searchCriteria any) ([]*sgp22.PendingNotification, error) {
	var request sgp22v3.RetrieveNotificationsListRequest
	var err error
	switch v := searchCriteria.(type) {
	case nil:
	case sgp22.SequenceNumber:
		request.SearchCriteria, err = bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(0), &v)
	case sgp22.NotificationEvent:
		if err := c.validateNotificationEvent(v); err != nil {
			return nil, err
		}
		request.SearchCriteria, err = bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(1), sgp22v3.NotificationEvent(v))
	default:
		return nil, errors.New("searchCriteria must be of type sgp22.SequenceNumber or sgp22.NotificationEvent")
	}
	if err != nil {
		return nil, fmt.Errorf("marshal notification search criteria: %w", err)
	}
	response, err := sgp22.InvokeAPDU(ctx, c.APDU, &request)
	if err != nil {
		return nil, err
	}
	var items []*sgp22.PendingNotification
	for _, n := range response.NotificationList {
		items = append(items, (*sgp22.PendingNotification)(n))
	}
	return items, nil
}

func (c *Client) validateNotificationEvent(event sgp22.NotificationEvent) error {
	if event > sgp22.NotificationEventRPMResult {
		return fmt.Errorf("unknown notification event %d", event)
	}
	if c.version == V2 && event > sgp22.NotificationEventDelete {
		return ErrV3Required
	}
	return nil
}

// RemoveNotificationFromList removes a notification from the eUICC's notification list.
//
// See SGP.22 v3.1 §5.7.11, ES10b.RemoveNotificationFromList.
func (c *Client) RemoveNotificationFromList(ctx context.Context, sequenceNumber sgp22.SequenceNumber) error {
	_, err := invokeCardWrite(ctx, c.APDU, &sgp22.NotificationSentRequest{
		SequenceNumber: sequenceNumber,
	})
	return err
}
