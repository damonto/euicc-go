package sgp22

import (
	"net/url"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

// region Section 5.6.1, ES9+.InitiateAuthentication

type ES9InitiateAuthenticationRequest struct {
	LPARSPCapability *bertlv.TLV `json:"lpaRspCapability"`
	Challenge        []byte      `json:"euiccChallenge"`
	Info1            []byte      `json:"euiccInfo1"`
	Address          string      `json:"smdpAddress"`
}

func (r *ES9InitiateAuthenticationRequest) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/initiateAuthentication")
}

func (r *ES9InitiateAuthenticationRequest) RemoteResponse() *ES9InitiateAuthenticationResponse {
	return new(ES9InitiateAuthenticationResponse)
}

type ES9InitiateAuthenticationResponse struct {
	LegacyCard        bool                 `json:"-"`
	CardCapabilities  sgp22.CapabilityBits `json:"-"`
	LPARSPCapability  *bertlv.TLV          `json:"-"`
	*sgp22.Header     `json:"header"`
	TransactionID     sgp22.HexString `json:"transactionId"`
	Signed1           *bertlv.TLV     `json:"serverSigned1"`
	OtherCertsInChain *bertlv.TLV     `json:"otherCertsInChain"`
	CRLList           *bertlv.TLV     `json:"crlList"`
	Signature1        *bertlv.TLV     `json:"serverSignature1"`
	UsedIssuer        *bertlv.TLV     `json:"euiccCiPKIdToBeUsed"`
	Certificate       *bertlv.TLV     `json:"serverCertificate"`
}

func (r *ES9InitiateAuthenticationResponse) CardRequest() *AuthenticateServerRequest {
	return &AuthenticateServerRequest{
		LegacyCard:        r.LegacyCard,
		CardCapabilities:  r.CardCapabilities,
		TransactionID:     r.TransactionID,
		LPARSPCapability:  r.LPARSPCapability,
		Signed1:           r.Signed1,
		OtherCertsInChain: r.OtherCertsInChain,
		CRLList:           r.CRLList,
		Signature1:        r.Signature1,
		UsedIssuer:        r.UsedIssuer,
		Certificate:       r.Certificate,
	}
}

// endregion

type ES9BoundProfilePackageRequest = sgp22.ES9BoundProfilePackageRequest[LoadBoundProfilePackageResponse]
type ES9BoundProfilePackageResponse = sgp22.ES9BoundProfilePackageResponse[LoadBoundProfilePackageResponse]

// region Section 5.6.3, ES9+.AuthenticateClient

type ES9AuthenticateClientRequest struct {
	LegacyCard              bool            `json:"-"`
	DeleteNotificationForDC *bertlv.TLV     `json:"deleteNotificationForDc,omitempty"`
	TransactionID           sgp22.HexString `json:"transactionId"`
	Response                *bertlv.TLV     `json:"authenticateServerResponse"`
}

func (r *ES9AuthenticateClientRequest) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/authenticateClient")
}

func (r *ES9AuthenticateClientRequest) RemoteResponse() *ES9AuthenticateClientResponse {
	return &ES9AuthenticateClientResponse{LegacyCard: r.LegacyCard}
}

func (r *ES9AuthenticateClientRequest) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 56) {
		return sgp22.ErrUnexpectedTag
	}
	r.Response = tlv
	return nil
}

func (r *ES9AuthenticateClientRequest) Valid() error {
	return sgp22.ValidateAuthenticateServerResponse(r.Response, r.TransactionID)
}

// ServerRspCapability bit positions from SGP.22 §5.7.13.
const (
	ServerEventListSigning        = 1
	ServerCancelForEmptyNames     = 3
	ServerCancelForSessionAborted = 4
)

type AuthenticationResultKind uint8

const (
	AuthenticationDownload AuthenticationResultKind = iota + 1
	AuthenticationEvents
	AuthenticationRPM
	AuthenticationDeviceChange
	AuthenticationWaiting
)

type ES9AuthenticateClientResponse struct {
	// ServerCapabilities is taken locally from the card-authenticated serverSigned1.
	ServerCapabilities sgp22.CapabilityBits `json:"-"`
	CardCapabilities   sgp22.CapabilityBits `json:"-"`
	LegacyCard         bool                 `json:"-"`
	// PendingRPMCI is derived locally from the authenticated server certificate chain.
	PendingRPMCI                string                   `json:"-"`
	Kind                        AuthenticationResultKind `json:"-"`
	Signed3                     *bertlv.TLV              `json:"smdpSigned3"`
	Signature3                  *bertlv.TLV              `json:"smdpSignature3"`
	Signed4                     *bertlv.TLV              `json:"smdpSigned4"`
	Signature4                  *bertlv.TLV              `json:"smdpSignature4"`
	Signed6                     *bertlv.TLV              `json:"smdpSigned6"`
	Signature6                  *bertlv.TLV              `json:"smdpSignature6"`
	ServiceProviderMessageForDC *bertlv.TLV              `json:"serviceProviderMessageForDc"`
	SMDSSigned2                 *bertlv.TLV              `json:"smdsSigned2"`
	SMDSSignature2              *bertlv.TLV              `json:"smdsSignature2"`
	EventEntries                []*EventEntry            `json:"eventEntries,omitempty"`
	*sgp22.Header               `json:"header"`
	TransactionID               sgp22.HexString `json:"transactionId"`
	ProfileMetadata             *bertlv.TLV     `json:"profileMetadata"`
	Signed2                     *bertlv.TLV     `json:"smdpSigned2"`
	Signature2                  *bertlv.TLV     `json:"smdpSignature2"`
	Certificate                 *bertlv.TLV     `json:"smdpCertificate"`
}

func (r *ES9AuthenticateClientResponse) CardRequest() *PrepareDownloadRequest {
	return &PrepareDownloadRequest{
		TransactionID:   r.TransactionID,
		ProfileMetadata: r.ProfileMetadata,
		Signed2:         r.Signed2,
		Signature2:      r.Signature2,
		Certificate:     r.Certificate,
	}
}

type ES9ConfirmDeviceChangeRequest struct {
	TransactionID sgp22.HexString `json:"transactionId"`
	Response      *bertlv.TLV     `json:"prepareDeviceChangeResponse"`
}

func (*ES9ConfirmDeviceChangeRequest) URL(addr *url.URL) *url.URL {
	return addr.JoinPath("/gsma/rsp3/es9plus/confirmDeviceChange")
}
func (*ES9ConfirmDeviceChangeRequest) RemoteResponse() *ES9ConfirmDeviceChangeResponse {
	return new(ES9ConfirmDeviceChangeResponse)
}

type ES9ConfirmDeviceChangeResponse struct {
	*sgp22.Header `json:"header"`
	TransactionID sgp22.HexString `json:"transactionId"`
	Signed5       *bertlv.TLV     `json:"smdpSigned5"`
	Signature5    *bertlv.TLV     `json:"smdpSignature5"`
}

type ES9CheckProgressRequest struct {
	SessionID sgp22.HexString `json:"dcSessionId"`
}

func (*ES9CheckProgressRequest) URL(addr *url.URL) *url.URL {
	return addr.JoinPath("/gsma/rsp3/es9plus/checkProgress")
}
func (*ES9CheckProgressRequest) RemoteResponse() *ES9CheckProgressResponse {
	return new(ES9CheckProgressResponse)
}

type ES9CheckProgressResponse struct {
	*sgp22.Header `json:"header"`
	RetryDelay    *int `json:"retryDelay"`
}
