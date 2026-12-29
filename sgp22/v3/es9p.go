package sgp22

import (
	"encoding/json"
	"net/url"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

type ES9BoundProfilePackageRequest = sgp22.ES9BoundProfilePackageRequest[LoadBoundProfilePackageResponse]
type ES9BoundProfilePackageResponse = sgp22.ES9BoundProfilePackageResponse[LoadBoundProfilePackageResponse]

// ServerRspCapability bit positions from SGP.22 §5.7.13.
const (
	ServerCRLStapling             = 0
	ServerEventListSigning        = 1
	ServerCancelForEmptyNames     = 3
	ServerCancelForSessionAborted = 4
)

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

func (r *ES9ConfirmDeviceChangeResponse) UnmarshalJSON(data []byte) error {
	type plain ES9ConfirmDeviceChangeResponse
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if err := sgp22.CheckSignedEncoding(data, map[string]*bertlv.TLV{"smdpSigned5": v.Signed5}); err != nil {
		return err
	}
	*r = ES9ConfirmDeviceChangeResponse(v)
	return nil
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
