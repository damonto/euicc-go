package sgp22

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
)

// Signed objects are DER. Only accept encodings that survive APDU or JSON
// forwarding byte-for-byte; the card verifies the signatures themselves.
func checkSignedEncoding(data []byte, fields map[string]*bertlv.TLV) error {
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

func (r *ES9InitiateAuthenticationResponse) UnmarshalJSON(data []byte) error {
	type plain ES9InitiateAuthenticationResponse
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if err := checkSignedEncoding(data, map[string]*bertlv.TLV{
		"serverSigned1": v.Signed1, "serverCertificate": v.Certificate,
		"otherCertsInChain": v.OtherCertsInChain, "crlList": v.CRLList,
	}); err != nil {
		return err
	}
	v.LegacyCard = r.LegacyCard
	*r = ES9InitiateAuthenticationResponse(v)
	return nil
}

func (r *ES9AuthenticateClientResponse) UnmarshalJSON(data []byte) error {
	type plain ES9AuthenticateClientResponse
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if err := checkSignedEncoding(data, map[string]*bertlv.TLV{
		"smdpSigned2": v.Signed2, "smdpCertificate": v.Certificate,
		"smdpSigned3": v.Signed3, "smdpSigned4": v.Signed4,
		"smdpSigned6": v.Signed6, "smdsSigned2": v.SMDSSigned2,
	}); err != nil {
		return err
	}
	v.LegacyCard = r.LegacyCard
	*r = ES9AuthenticateClientResponse(v)
	return nil
}

func (r *ES9ConfirmDeviceChangeResponse) UnmarshalJSON(data []byte) error {
	type plain ES9ConfirmDeviceChangeResponse
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if err := checkSignedEncoding(data, map[string]*bertlv.TLV{"smdpSigned5": v.Signed5}); err != nil {
		return err
	}
	*r = ES9ConfirmDeviceChangeResponse(v)
	return nil
}
