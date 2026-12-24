package sgp22

import (
	"net/url"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

// region Section 5.6.1, ES9+.InitiateAuthentication

type ES9InitiateAuthenticationRequest struct {
	Challenge []byte `json:"euiccChallenge"`
	Info1     []byte `json:"euiccInfo1"`
	Address   string `json:"smdpAddress"`
}

func (r *ES9InitiateAuthenticationRequest) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/initiateAuthentication")
}

func (r *ES9InitiateAuthenticationRequest) RemoteResponse() *ES9InitiateAuthenticationResponse {
	return new(ES9InitiateAuthenticationResponse)
}

type ES9InitiateAuthenticationResponse struct {
	*sgp22.Header `json:"header"`
	TransactionID sgp22.HexString `json:"transactionId"`
	Signed1       *bertlv.TLV     `json:"serverSigned1"`
	Signature1    *bertlv.TLV     `json:"serverSignature1"`
	UsedIssuer    *bertlv.TLV     `json:"euiccCiPKIdToBeUsed"`
	Certificate   *bertlv.TLV     `json:"serverCertificate"`
}

func (r *ES9InitiateAuthenticationResponse) CardRequest() *AuthenticateServerRequest {
	return &AuthenticateServerRequest{
		TransactionID: r.TransactionID,
		Signed1:       r.Signed1,
		Signature1:    r.Signature1,
		UsedIssuer:    r.UsedIssuer,
		Certificate:   r.Certificate,
	}
}

// endregion

type ES9BoundProfilePackageRequest = sgp22.ES9BoundProfilePackageRequest[LoadBoundProfilePackageResponse]
type ES9BoundProfilePackageResponse = sgp22.ES9BoundProfilePackageResponse[LoadBoundProfilePackageResponse]

// region Section 5.6.3, ES9+.AuthenticateClient

type ES9AuthenticateClientRequest struct {
	TransactionID sgp22.HexString `json:"transactionId"`
	Response      *bertlv.TLV     `json:"authenticateServerResponse"`
}

func (r *ES9AuthenticateClientRequest) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/authenticateClient")
}

func (r *ES9AuthenticateClientRequest) RemoteResponse() *ES9AuthenticateClientResponse {
	return new(ES9AuthenticateClientResponse)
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

type ES9AuthenticateClientResponse struct {
	EventEntries    []*EventEntry `json:"eventEntries,omitempty"`
	*sgp22.Header   `json:"header"`
	TransactionID   sgp22.HexString `json:"transactionId"`
	ProfileMetadata *bertlv.TLV     `json:"profileMetadata"`
	Signed2         *bertlv.TLV     `json:"smdpSigned2"`
	Signature2      *bertlv.TLV     `json:"smdpSignature2"`
	Certificate     *bertlv.TLV     `json:"smdpCertificate"`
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
