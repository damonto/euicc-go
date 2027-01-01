package lpa

import (
	"bytes"
	"context"
	"errors"

	"github.com/damonto/euicc-go/sgp22"
	sgp22v2 "github.com/damonto/euicc-go/sgp22/v2"
)

func (c *Client) authenticateServerV2(ctx context.Context, r *serverAuthentication) (*sgp22.AuthenticateClientRequest, error) {
	return sgp22.InvokeAPDU(ctx, c.APDU, &sgp22v2.AuthenticateServerRequest{
		CardCapabilities: r.session.cardCaps,
		TransactionID:    r.TransactionID,
		Signed1:          r.Signed1,
		Signature1:       r.Signature1,
		UsedIssuer:       r.UsedIssuer,
		Certificate:      r.Certificate,
		MatchingID:       r.MatchingID,
		IMEI:             r.IMEI,
		Capabilities:     r.Capabilities,
	})
}

// A v2 discovery event can point to either another SM-DS or an SM-DP+.
func (request *serverAuthentication) authenticateDiscoveryV2(ctx context.Context) (*authenticatedSession, error) {
	const cancelReason = sgp22.CancelSessionReasonUndefined
	session := request.session
	resp, err := request.exchange(ctx, cancelReason)
	if err != nil {
		return nil, err
	}
	if resp.EventEntries == nil {
		return session.finishAuthentication(ctx, request, resp, cancelReason)
	}
	events, err := validateV2EventList(resp, session.id)
	if err != nil {
		return nil, session.cancel(ctx, cancelReason, err)
	}
	return &authenticatedSession{rspSession: session, operation: events}, nil
}

// The v2 ES11 response carries a plain event list on the common endpoint.
func validateV2EventList(resp *sgp22.AuthenticateClientResponse, id []byte) (discoveryEvents, error) {
	if !bytes.Equal(resp.TransactionID, id) {
		return nil, errors.New("SM-DS transaction ID mismatch")
	}
	for _, result := range signedAuthenticationResults(resp) {
		if result.signed != nil || result.signature != nil {
			return nil, errors.New("ambiguous SM-DS event response")
		}
	}
	if resp.Certificate != nil || resp.ProfileMetadata != nil || resp.ServiceProviderMessageForDC != nil {
		return nil, errors.New("ambiguous SM-DS event response")
	}
	entries := make(discoveryEvents, len(resp.EventEntries))
	for i, event := range resp.EventEntries {
		if event == nil || event.EventID == "" || !validFQDN(event.Address) {
			return nil, errors.New("invalid SM-DS event")
		}
		entries[i] = sgp22.EventEntry{EventID: event.EventID, Address: event.Address}
	}
	return entries, nil
}
