package sgp22_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"testing"

	"github.com/damonto/euicc-go/sgp22"
)

type statusReply string

func (r statusReply) SendRequest(ctx context.Context, _ *url.URL, _, response any) error {
	return json.Unmarshal([]byte(r), response)
}

func TestInvokeHTTPServerError(t *testing.T) {
	req := new(sgp22.InitiateAuthenticationRequest)
	addr := &url.URL{Scheme: "https", Host: "dp.example"}
	reply := statusReply(`{"header":{"functionExecutionStatus":{"status":"Failed","statusCodeData":{"subjectIdentifier":"profile","subjectCode":"8.1","reasonCode":"4.8","message":"storage full"}}}}`)
	_, err := sgp22.InvokeHTTP(t.Context(), reply, addr, req)
	var server *sgp22.ServerError
	var details *sgp22.StatusCodeData
	if !errors.As(err, &server) || server.Status != sgp22.StatusFailed || !errors.As(err, &details) || server.Details != details || details.SubjectIdentifier != "profile" || details.SubjectCode != "8.1" || details.ReasonCode != "4.8" || details.Message != "storage full" {
		t.Fatalf("server status: %+v, %v", server, err)
	}
	_, err = sgp22.InvokeHTTP(t.Context(), statusReply(`{"header":{"functionExecutionStatus":{"status":"Expired"}}}`), addr, req)
	if !errors.As(err, &server) || server.Status != sgp22.StatusExpired || server.Details != nil || errors.As(err, &details) {
		t.Fatalf("status without details: %+v, %v", server, err)
	}
}
