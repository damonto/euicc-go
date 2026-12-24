package sgp22

import (
	"net/url"

	"github.com/damonto/euicc-go/sgp22"
)

// region Section 5.8.2, ES11.AuthenticateClient

type ES11AuthenticateClientRequest struct{ *ES9AuthenticateClientRequest }

func (r *ES11AuthenticateClientRequest) RemoteResponse() *ES11AuthenticateClientResponse {
	return new(ES11AuthenticateClientResponse)
}

type ES11AuthenticateClientResponse struct {
	*sgp22.Header `json:"header"`
	TransactionID sgp22.HexString `json:"transactionId"`
	EventEntries  []*EventEntry   `json:"eventEntries"`
}

type EventEntry struct {
	EventID string `json:"eventId"`
	Address string `json:"rspServerAddress"`
}

func (e *EventEntry) URL() *url.URL {
	return &url.URL{Scheme: "https", Host: e.Address}
}

// endregion
