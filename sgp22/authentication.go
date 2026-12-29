package sgp22

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/damonto/euicc-go/bertlv"
)

// InitiateAuthenticationRequest is the request for the shared ES9+ endpoint.
type InitiateAuthenticationRequest struct {
	Challenge        []byte      `json:"euiccChallenge"`
	Info1            []byte      `json:"euiccInfo1"`
	Address          string      `json:"smdpAddress"`
	LPARSPCapability *bertlv.TLV `json:"lpaRspCapability,omitempty"`
}

func (*InitiateAuthenticationRequest) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/initiateAuthentication")
}

func (*InitiateAuthenticationRequest) RemoteResponse() *InitiateAuthenticationResponse {
	return new(InitiateAuthenticationResponse)
}

// InitiateAuthenticationResponse holds the server's signed offer. The LPA
// checks the offer and selects the fields it can pass to the eUICC.
type InitiateAuthenticationResponse struct {
	*Header           `json:"header"`
	TransactionID     HexString   `json:"transactionId"`
	Signed1           *bertlv.TLV `json:"serverSigned1"`
	Signature1        *bertlv.TLV `json:"serverSignature1"`
	UsedIssuer        *bertlv.TLV `json:"euiccCiPKIdToBeUsed"`
	Certificate       *bertlv.TLV `json:"serverCertificate"`
	OtherCertsInChain *bertlv.TLV `json:"otherCertsInChain"`
	CRLList           *bertlv.TLV `json:"crlList"`
}

func (r *InitiateAuthenticationResponse) UnmarshalJSON(data []byte) error {
	type plain InitiateAuthenticationResponse
	var wire plain
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if err := CheckSignedEncoding(data, map[string]*bertlv.TLV{
		"serverSigned1": wire.Signed1, "serverCertificate": wire.Certificate,
		"otherCertsInChain": wire.OtherCertsInChain, "crlList": wire.CRLList,
	}); err != nil {
		return err
	}
	*r = InitiateAuthenticationResponse(wire)
	return nil
}

// AuthenticateClientRequest forwards the card's authentication result to ES9+.
type AuthenticateClientRequest struct {
	TransactionID           HexString   `json:"transactionId"`
	Response                *bertlv.TLV `json:"authenticateServerResponse"`
	DeleteNotificationForDC *bertlv.TLV `json:"deleteNotificationForDc,omitempty"`
}

func (*AuthenticateClientRequest) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/authenticateClient")
}

func (*AuthenticateClientRequest) RemoteResponse() *AuthenticateClientResponse {
	return new(AuthenticateClientResponse)
}

func (r *AuthenticateClientRequest) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 56) {
		return ErrUnexpectedTag
	}
	r.Response = tlv
	return nil
}

func (r *AuthenticateClientRequest) Valid() error {
	return ValidateAuthenticateServerResponse(r.Response, r.TransactionID)
}

// DiscoveryRecord is the unsigned event record in an ES11 v2 response.
type DiscoveryRecord struct {
	EventID string `json:"eventId"`
	Address string `json:"rspServerAddress"`
}

func (e *DiscoveryRecord) URL() *url.URL {
	return &url.URL{Scheme: "https", Host: e.Address}
}

// AuthenticateClientResponse is the wire envelope for the shared endpoint.
// Consumers must validate the returned choice against the current session.
type AuthenticateClientResponse struct {
	*Header                     `json:"header"`
	TransactionID               HexString          `json:"transactionId"`
	ProfileMetadata             *bertlv.TLV        `json:"profileMetadata"`
	Certificate                 *bertlv.TLV        `json:"smdpCertificate"`
	Signed2                     *bertlv.TLV        `json:"smdpSigned2"`
	Signature2                  *bertlv.TLV        `json:"smdpSignature2"`
	Signed3                     *bertlv.TLV        `json:"smdpSigned3"`
	Signature3                  *bertlv.TLV        `json:"smdpSignature3"`
	Signed4                     *bertlv.TLV        `json:"smdpSigned4"`
	Signature4                  *bertlv.TLV        `json:"smdpSignature4"`
	Signed6                     *bertlv.TLV        `json:"smdpSigned6"`
	Signature6                  *bertlv.TLV        `json:"smdpSignature6"`
	ServiceProviderMessageForDC *bertlv.TLV        `json:"serviceProviderMessageForDc"`
	SMDSSigned2                 *bertlv.TLV        `json:"smdsSigned2"`
	SMDSSignature2              *bertlv.TLV        `json:"smdsSignature2"`
	EventEntries                []*DiscoveryRecord `json:"eventEntries,omitempty"`
}

func (r *AuthenticateClientResponse) UnmarshalJSON(data []byte) error {
	type plain AuthenticateClientResponse
	var wire plain
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if err := CheckSignedEncoding(data, map[string]*bertlv.TLV{
		"smdpSigned2": wire.Signed2, "smdpCertificate": wire.Certificate,
		"smdpSigned3": wire.Signed3, "smdpSigned4": wire.Signed4,
		"smdpSigned6": wire.Signed6, "smdsSigned2": wire.SMDSSigned2,
	}); err != nil {
		return err
	}
	*r = AuthenticateClientResponse(wire)
	return nil
}

// CheckSignedEncoding checks that DER objects survive decoding and forwarding
// byte-for-byte. The eUICC verifies the signatures themselves.
func CheckSignedEncoding(data []byte, fields map[string]*bertlv.TLV) error {
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	for name, parsed := range fields {
		if parsed == nil {
			continue
		}
		var original []byte
		if err := json.Unmarshal(wire[name], &original); err != nil {
			return err
		}
		encoded, err := parsed.Bytes()
		if err != nil {
			return err
		}
		if !bytes.Equal(encoded, original) {
			return fmt.Errorf("noncanonical DER in %s", name)
		}
	}
	return nil
}
