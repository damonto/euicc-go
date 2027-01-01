package sgp22

import (
	"context"
	"net/url"

	"github.com/damonto/euicc-go/bertlv"
)

// ResponseAPDUUnmarshaler opts a response into receiving the original APDU data
// after transport reassembly and status-word handling. Transmitters should
// prefer this method to UnmarshalBERTLV when the response implements both.
type ResponseAPDUUnmarshaler interface {
	UnmarshalResponseAPDU(data []byte) error
}

type Transmitter interface {
	Transmit(context.Context, bertlv.Marshaler, bertlv.Unmarshaler) error
	TransmitRaw(context.Context, []byte) ([]byte, error)
}

type CardRequest[R CardResponse] interface {
	bertlv.Marshaler
	CardResponse() R
}

type CardResponse interface {
	bertlv.Unmarshaler
	Valid() error
}

func InvokeAPDU[I CardRequest[O], O CardResponse](ctx context.Context, transmitter Transmitter, request I) (O, error) {
	response := request.CardResponse()
	err := transmitter.Transmit(ctx, request, response)
	if err == nil {
		err = response.Valid()
	}
	return response, err
}

type HTTPClient interface {
	SendRequest(ctx context.Context, url *url.URL, request, response any) error
}

type HTTPRequest[R HTTPResponse] interface {
	URL(*url.URL) *url.URL
	RemoteResponse() R
}

type HTTPResponse interface {
	FunctionExecutionStatus() *ExecutionStatus
}

func InvokeHTTP[I HTTPRequest[O], O HTTPResponse](ctx context.Context, client HTTPClient, address *url.URL, request I) (O, error) {
	response := request.RemoteResponse()
	if err := client.SendRequest(ctx, request.URL(address), request, response); err != nil {
		return response, err
	}
	return response, response.FunctionExecutionStatus().Err()
}
