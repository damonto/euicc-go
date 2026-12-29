package lpa

import (
	"github.com/damonto/euicc-go/sgp22"
	sgp22v2 "github.com/damonto/euicc-go/sgp22/v2"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// Send v2 requests but use the LPA's full response decoders to check signed
// DER and detect unexpected v3 fields that a v2 decoder would ignore.
type v2InitiateAuthentication struct {
	sgp22v2.ES9InitiateAuthenticationRequest
}

func (*v2InitiateAuthentication) RemoteResponse() *sgp22v3.ES9InitiateAuthenticationResponse {
	return new(sgp22v3.ES9InitiateAuthenticationResponse)
}

type v2AuthenticateClient struct {
	*sgp22v2.ES9AuthenticateClientRequest
}

func (*v2AuthenticateClient) RemoteResponse() *sgp22v3.ES9AuthenticateClientResponse {
	return new(sgp22v3.ES9AuthenticateClientResponse)
}

func (c *Client) authenticateServerV2(r *sgp22v3.AuthenticateServerRequest) (*v2AuthenticateClient, error) {
	// TAC is identical in both editions. Full IMEIs have different check digit layouts.
	id := sgp22v2.IMEI(r.IMEI)
	if len(id) == 8 {
		var err error
		id, err = sgp22v2.NewIMEI(r.IMEI.String())
		if err != nil {
			return nil, err
		}
	}
	card, err := sgp22.InvokeAPDU(c.APDU, &sgp22v2.AuthenticateServerRequest{
		CardCapabilities: r.CardCapabilities,
		TransactionID:    r.TransactionID,
		Signed1:          r.Signed1,
		Signature1:       r.Signature1,
		UsedIssuer:       r.UsedIssuer,
		Certificate:      r.Certificate,
		MatchingID:       r.MatchingID,
		IMEI:             id,
		Capabilities:     sgp22.DeviceCapabilities{Releases: r.Capabilities.Releases, NAI: r.Capabilities.NAI},
	})
	if err != nil {
		return nil, err
	}
	return &v2AuthenticateClient{card}, nil
}
