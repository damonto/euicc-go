package lpa

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// serverAuthentication holds the server offer and the local operation to
// authenticate. IMEI is encoded for the client's selected edition.
type serverAuthentication struct {
	*sgp22.InitiateAuthenticationResponse
	session                 rspSession
	LPARSPCapability        *bertlv.TLV
	ContextKind             sgp22v3.AuthenticationContext
	Operation               sgp22v3.RSPOperation
	ICCID                   sgp22.ICCID
	TargetEID, TargetTAC    []byte
	MatchingIDSource        *bertlv.TLV
	DeleteNotificationForDC *bertlv.TLV
	DeviceTestMode          bool
	IMEI, MatchingID        []byte
	Capabilities            sgp22.DeviceCapabilities
}

func (c *Client) authenticationRequest(ctx context.Context, address *url.URL, oid, matching string, device DeviceInfo, ciIndicator string) (*serverAuthentication, error) {
	id, err := device.identifier(c.version)
	if err != nil {
		return nil, err
	}
	req, err := c.initiateAuthentication(ctx, address, oid, ciIndicator)
	if err != nil {
		return nil, err
	}
	req.DeviceTestMode = device.TestMode
	req.IMEI = id
	if matching != "" {
		req.MatchingID = []byte(matching)
	}
	req.Capabilities = device.Capabilities
	return req, nil
}

type signedPayload struct {
	signed, signature *bertlv.TLV
}

type authenticatedOperation interface{ authenticatedOperation() }

type downloadAuthorization struct {
	signedPayload
	metadata, certificate *bertlv.TLV
	pendingRPMCI          string
}

type discoveryEvents []sgp22.EventEntry

type rpmAuthorization struct {
	signedPayload
	pendingCI string
}

type deviceChangeAuthorization struct {
	signedPayload
	providerMessage *bertlv.TLV
}

type profileRecoveryAuthorization struct{ signedPayload }

type deviceChangeWait struct{ signedPayload }

func (downloadAuthorization) authenticatedOperation()        {}
func (discoveryEvents) authenticatedOperation()              {}
func (rpmAuthorization) authenticatedOperation()             {}
func (deviceChangeAuthorization) authenticatedOperation()    {}
func (profileRecoveryAuthorization) authenticatedOperation() {}
func (deviceChangeWait) authenticatedOperation()             {}

type authenticatedSession struct {
	rspSession
	operation authenticatedOperation
}

func (request *serverAuthentication) exchange(ctx context.Context, cancelReason sgp22.CancelSessionReason) (*sgp22.AuthenticateClientResponse, error) {
	session := request.session
	card, err := session.authenticateServer(ctx, request)
	if err != nil {
		return nil, err
	}
	resp, err := sgp22.InvokeHTTP(ctx, session.client.HTTP, session.address, card)
	if err != nil {
		return nil, session.cancel(ctx, cancelReason, err)
	}
	return resp, nil
}

func (request *serverAuthentication) authenticate(ctx context.Context) (*authenticatedSession, error) {
	const cancelReason = sgp22v3.CancelSessionReasonSessionAborted
	resp, err := request.exchange(ctx, cancelReason)
	if err != nil {
		return nil, err
	}
	return request.session.finishAuthentication(ctx, request, resp, cancelReason)
}

func (session rspSession) authenticateServer(ctx context.Context, request *serverAuthentication) (*sgp22.AuthenticateClientRequest, error) {
	needsCommonFields := request.Operation&^sgp22v3.OperationDownload != 0 || len(request.ICCID) != 0
	needsV3 := needsCommonFields || request.ContextKind != sgp22v3.ContextCommon || request.DeleteNotificationForDC != nil ||
		request.TargetEID != nil || request.TargetTAC != nil
	if session.client.version == V2 {
		if needsV3 {
			return nil, ErrV3Required
		}
		return session.client.authenticateServerV2(ctx, request)
	}
	if needsV3 && session.serverCaps == nil {
		return nil, errors.New("requested operation requires a signed v3 server context")
	}
	caps := session.cardCaps
	if caps != nil && request.ContextKind != sgp22v3.ContextCommon && !caps.Has(sgp22v3.RSPDeviceChange) {
		return nil, errors.New("card does not support device change")
	}
	if caps != nil && request.Operation == sgp22v3.OperationRPM && !caps.Has(sgp22.RSPRemoteProfileManagement) {
		return nil, errors.New("card does not support RPM")
	}
	wire := request.v3CardRequest()
	if request.ContextKind == sgp22v3.ContextCommon && (session.serverCaps == nil || caps != nil && !caps.Has(sgp22v3.RSPCommonAuthenticationV3)) {
		if needsCommonFields {
			return nil, errors.New("card does not support v3 common authentication fields")
		}
		wire.MatchingIDSource = nil
	}
	return sgp22.InvokeAPDU(ctx, session.client.APDU, wire)
}

func (r *serverAuthentication) v3CardRequest() *sgp22v3.AuthenticateServerRequest {
	return &sgp22v3.AuthenticateServerRequest{
		CardCapabilities: r.session.cardCaps, LPARSPCapability: r.LPARSPCapability,
		TransactionID: r.TransactionID, Signed1: r.Signed1, Signature1: r.Signature1,
		UsedIssuer: r.UsedIssuer, Certificate: r.Certificate, OtherCertsInChain: r.OtherCertsInChain, CRLList: r.CRLList,
		ContextKind: r.ContextKind, Operation: r.Operation, ICCID: r.ICCID,
		TargetEID: r.TargetEID, TargetTAC: r.TargetTAC, MatchingIDSource: r.MatchingIDSource,
		DeleteNotificationForDC: r.DeleteNotificationForDC, DeviceTestMode: r.DeviceTestMode,
		IMEI: r.IMEI, MatchingID: r.MatchingID,
		Capabilities: sgp22v3.DeviceCapabilities{
			Releases: r.Capabilities.Releases, NAI: r.Capabilities.NAI,
			FormFactor: r.Capabilities.V3.FormFactor, CATClasses: r.Capabilities.V3.CATClasses,
		},
	}
}

type signedOperationKind uint8

const (
	signedDownload signedOperationKind = iota + 1
	signedDiscovery
	signedRPM
	signedDeviceChange
	signedDeviceChangeWait
)

type signedOperation struct {
	kind signedOperationKind
	signedPayload
}

func signedAuthenticationResults(resp *sgp22.AuthenticateClientResponse) [5]signedOperation {
	return [...]signedOperation{
		{signedDownload, signedPayload{resp.Signed2, resp.Signature2}},
		{signedDiscovery, signedPayload{resp.SMDSSigned2, resp.SMDSSignature2}},
		{signedRPM, signedPayload{resp.Signed3, resp.Signature3}},
		{signedDeviceChange, signedPayload{resp.Signed4, resp.Signature4}},
		{signedDeviceChangeWait, signedPayload{resp.Signed6, resp.Signature6}},
	}
}

func signedAuthenticationResult(resp *sgp22.AuthenticateClientResponse, id []byte) (signedOperation, error) {
	if !bytes.Equal(resp.TransactionID, id) {
		return signedOperation{}, errors.New("authenticateClient transaction ID mismatch")
	}
	if resp.EventEntries != nil {
		return signedOperation{}, errors.New("unsigned SM-DS response")
	}
	var selected signedOperation
	for _, result := range signedAuthenticationResults(resp) {
		if result.signed == nil && result.signature == nil {
			continue
		}
		if selected.kind != 0 || !hasTag(result.signed, bertlv.Universal.Constructed(16)) || !validSignature(result.signature) {
			return signedOperation{}, errors.New("ambiguous or incomplete authenticateClient response")
		}
		signedID := result.signed.Find(bertlv.ContextSpecific.Primitive(0))
		if len(signedID) != 1 || !bytes.Equal(signedID[0].Value, id) {
			return signedOperation{}, errors.New("signed authenticateClient transaction ID mismatch")
		}
		selected = result
	}
	if selected.kind == 0 {
		return signedOperation{}, errors.New("missing authenticateClient result")
	}
	return selected, nil
}

func (session rspSession) finishAuthentication(ctx context.Context, request *serverAuthentication, resp *sgp22.AuthenticateClientResponse, reason sgp22.CancelSessionReason) (*authenticatedSession, error) {
	result, err := signedAuthenticationResult(resp, session.id)
	if err != nil {
		return nil, session.cancel(ctx, reason, err)
	}
	pendingCI, err := session.validateOperation(request, resp, result)
	if err != nil {
		return nil, session.cancel(ctx, reason, err)
	}
	var operation authenticatedOperation
	switch result.kind {
	case signedDownload:
		operation = downloadAuthorization{
			signedPayload: result.signedPayload, metadata: resp.ProfileMetadata,
			certificate: resp.Certificate, pendingRPMCI: pendingCI,
		}
	case signedDiscovery:
		operation, err = session.verifyDiscovery(ctx, request, result.signedPayload)
		if err != nil {
			return nil, err
		}
	case signedRPM:
		operation = rpmAuthorization{signedPayload: result.signedPayload, pendingCI: pendingCI}
	case signedDeviceChange:
		if request.ContextKind == sgp22v3.ContextProfileRecovery {
			operation = profileRecoveryAuthorization{signedPayload: result.signedPayload}
		} else {
			operation = deviceChangeAuthorization{signedPayload: result.signedPayload, providerMessage: resp.ServiceProviderMessageForDC}
		}
	case signedDeviceChangeWait:
		operation = deviceChangeWait{signedPayload: result.signedPayload}
	default:
		return nil, session.cancel(ctx, reason, errors.New("unsupported authenticateClient result"))
	}
	return &authenticatedSession{rspSession: session, operation: operation}, nil
}

func (session rspSession) validateOperation(request *serverAuthentication, resp *sgp22.AuthenticateClientResponse, result signedOperation) (string, error) {
	var pendingRPM bool
	if result.kind == signedDownload {
		flags := result.signed.Find(bertlv.Universal.Primitive(5))
		if len(flags) > 1 || len(flags) == 1 && len(flags[0].Value) != 0 {
			return "", errors.New("invalid signed rpmPending flag")
		}
		pendingRPM = len(flags) != 0
		if !hasTag(resp.ProfileMetadata, bertlv.ContextSpecific.Constructed(37)) {
			return "", errors.New("invalid profileMetadata")
		}
		if !hasTag(resp.Certificate, bertlv.Universal.Constructed(16)) {
			return "", errors.New("invalid smdpCertificate")
		}
	} else if resp.ProfileMetadata != nil || resp.Certificate != nil {
		return "", errors.New("unexpected profile metadata in authenticateClient response")
	}
	if session.serverCaps == nil && (result.kind != signedDownload || pendingRPM) {
		return "", errors.New("unexpected v3 operation in a download-only session")
	}
	if (pendingRPM || result.kind == signedRPM) && session.cardCaps != nil && !session.cardCaps.Has(sgp22.RSPRemoteProfileManagement) {
		return "", errors.New("card does not support RPM")
	}
	if resp.ServiceProviderMessageForDC != nil && (request.ContextKind != sgp22v3.ContextDeviceChange || result.kind != signedDeviceChange) {
		return "", errors.New("unexpected device change message")
	}
	switch request.ContextKind {
	case sgp22v3.ContextCommon:
		if result.kind == signedDeviceChange || result.kind == signedDeviceChangeWait {
			return "", errors.New("unexpected device change response")
		}
	case sgp22v3.ContextDeviceChange:
		if result.kind != signedDeviceChange && result.kind != signedDeviceChangeWait {
			return "", errors.New("expected device change response")
		}
	case sgp22v3.ContextProfileRecovery:
		if result.kind != signedDeviceChange {
			return "", errors.New("expected profile recovery response")
		}
	}
	if result.kind == signedDiscovery {
		if !session.serverCaps.Has(sgp22v3.ServerEventListSigning) {
			return "", errors.New("SM-DS did not advertise event list signing")
		}
		if session.cardCaps != nil && !session.cardCaps.Has(sgp22v3.RSPSignedSMDSResponse) {
			return "", errors.New("card does not support signed SM-DS verification")
		}
	}
	if pendingRPM || result.kind == signedRPM && result.signed.First(bertlv.ContextSpecific.Primitive(2)) != nil {
		key, err := serverAuthorityKeyID(request)
		if err != nil {
			return "", err
		}
		return strings.ToUpper(hex.EncodeToString(key)), nil
	}
	return "", nil
}

func (session rspSession) verifyDiscovery(ctx context.Context, request *serverAuthentication, proof signedPayload) (discoveryEvents, error) {
	if _, err := sgp22.InvokeAPDU(ctx, session.client.APDU, &sgp22v3.VerifySmdsResponseRequest{Signed2: proof.signed, Signature2: proof.signature}); err != nil {
		return nil, err
	}
	entries, err := sgp22v3.DecodeEventList(proof.signed)
	if err != nil {
		return nil, err
	}
	source, err := certificateOID(request.Certificate)
	if err != nil {
		return nil, err
	}
	for index := range entries {
		if !validFQDN(entries[index].Address) {
			return nil, errors.New("invalid signed SM-DS address")
		}
		entries[index].SourceOID = source
	}
	return entries, nil
}
