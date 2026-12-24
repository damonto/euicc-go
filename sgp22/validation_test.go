package sgp22_test

import (
	"errors"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v2 "github.com/damonto/euicc-go/sgp22/v2"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func TestLoadBoundProfilePackageRequestRejectsNilPackage(t *testing.T) {
	for _, req := range []bertlv.Marshaler{new(sgp22v2.LoadBoundProfilePackageRequest), new(sgp22v3.LoadBoundProfilePackageRequest)} {
		if _, err := req.MarshalBERTLV(); err == nil {
			t.Error("MarshalBERTLV() error = nil for missing bound profile package")
		}
	}
}

func TestHTTPResponsesHandleMissingExecutionStatus(t *testing.T) {
	responses := map[string]sgp22.HTTPResponse{
		"v2 initiate authentication": new(sgp22v2.ES9InitiateAuthenticationResponse),
		"v2 bound profile package":   new(sgp22v2.ES9BoundProfilePackageResponse),
		"v2 authenticate client":     new(sgp22v2.ES9AuthenticateClientResponse),
		"cancel session":             new(sgp22.ES9CancelSessionResponse),
		"v2 discovery":               new(sgp22v2.ES11AuthenticateClientResponse),
		"v3 initiate authentication": new(sgp22v3.ES9InitiateAuthenticationResponse),
		"v3 bound profile package":   new(sgp22v3.ES9BoundProfilePackageResponse),
		"v3 authenticate client":     new(sgp22v3.ES9AuthenticateClientResponse),
		"v3 discovery":               new(sgp22v3.ES11AuthenticateClientResponse),
	}
	for name, response := range responses {
		t.Run(name, func(t *testing.T) {
			status := response.FunctionExecutionStatus()
			var server *sgp22.ServerError
			if err := status.Err(); err == nil || errors.As(err, &server) {
				t.Errorf("FunctionExecutionStatus() = %#v, want a missing-status error", status)
			}
		})
	}
}

func TestEmptyHeaderHasNoExecutionStatus(t *testing.T) {
	response := sgp22.ES9CancelSessionResponse{Header: new(sgp22.Header)}
	if err := response.FunctionExecutionStatus().Err(); err == nil {
		t.Fatal("empty header reported success")
	}
}
