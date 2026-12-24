package sgp22_test

import (
	"encoding/json"
	"errors"
	"net/url"
	"testing"

	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type statusReply string

func (r statusReply) SendRequest(_ *url.URL, _, response any) error {
	return json.Unmarshal([]byte(r), response)
}

func TestInvokeHTTPServerError(t *testing.T) {
	req := new(sgp22v3.ES9InitiateAuthenticationRequest)
	addr := &url.URL{Scheme: "https", Host: "dp.example"}
	reply := statusReply(`{"header":{"functionExecutionStatus":{"status":"Failed","statusCodeData":{"subjectIdentifier":"profile","subjectCode":"8.1","reasonCode":"4.8","message":"storage full"}}}}`)
	_, err := sgp22.InvokeHTTP(reply, addr, req)
	var server *sgp22.ServerError
	var details *sgp22.StatusCodeData
	if !errors.As(err, &server) || server.Status != "Failed" || !errors.As(err, &details) || server.Details != details || details.SubjectIdentifier != "profile" || details.SubjectCode != "8.1" || details.ReasonCode != "4.8" || details.Message != "storage full" {
		t.Fatalf("server status: %+v, %v", server, err)
	}
	_, err = sgp22.InvokeHTTP(statusReply(`{"header":{"functionExecutionStatus":{"status":"Expired"}}}`), addr, req)
	if !errors.As(err, &server) || server.Status != "Expired" || server.Details != nil || errors.As(err, &details) {
		t.Fatalf("status without details: %+v, %v", server, err)
	}
}
