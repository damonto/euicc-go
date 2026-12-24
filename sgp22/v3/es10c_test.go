package sgp22

import (
	"errors"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

func TestProfileOperationTargetPort(t *testing.T) {
	port := byte(3)
	for _, tc := range []struct {
		operation sgp22.ProfileOperation
		port      byte
		valid     bool
	}{{sgp22.EnableProfile, 3, true}, {sgp22.EnableProfile, 32, false}, {sgp22.DisableProfile, 3, false}, {sgp22.DeleteProfile, 3, false}} {
		request := ProfileOperationRequest{Operation: tc.operation, TargetPort: &tc.port, Identifier: bertlv.NewValue(sgp22.TagICCID, []byte{1})}
		wire, err := request.MarshalBERTLV()
		if !tc.valid {
			if err == nil {
				t.Fatalf("operation %v accepted port %d", tc.operation, tc.port)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		target := wire.First(bertlv.ContextSpecific.Primitive(2))
		if target == nil || len(target.Value) != 1 || target.Value[0] != port {
			t.Fatalf("target port = %+v", target)
		}
		outcome := bertlv.NewChildren(wire.Tag, bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), []byte{0}), bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), []byte{port}))
		response := request.CardResponse()
		if err := response.UnmarshalBERTLV(outcome); err != nil || response.TargetPort == nil || *response.TargetPort != port {
			t.Fatalf("response = %+v, err %v", response, err)
		}
	}
}

func TestV3ProfileOperationErrors(t *testing.T) {
	for _, tc := range []struct {
		op     sgp22.ProfileOperation
		result byte
		name   string
	}{
		{sgp22.DeleteProfile, 4, "disallowedInTestMode"},
		{sgp22.DisableProfile, 6, "disallowedByEnterpriseRule"},
		{sgp22.DeleteProfile, 7, "commandError"},
		{sgp22.EnableProfile, 9, "disallowedForRpm"},
		{sgp22.EnableProfile, 10, "noEsimPortAvailable"},
	} {
		r := (&ProfileOperationRequest{Operation: tc.op}).CardResponse()
		data := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(uint64(tc.op)), bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), []byte{tc.result}))
		if err := r.UnmarshalBERTLV(data); err != nil {
			t.Fatal(err)
		}
		var opErr *sgp22.ProfileOperationError
		if err := r.Valid(); !errors.As(err, &opErr) || opErr.ResultName() != tc.name {
			t.Fatalf("%s %d: %v", tc.op, tc.result, err)
		}
	}
}

func TestFailedEnableCannotAssignTargetPort(t *testing.T) {
	result := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(49),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), []byte{10}),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), []byte{1}))
	resp := (&ProfileOperationRequest{Operation: sgp22.EnableProfile}).CardResponse()
	if err := resp.UnmarshalBERTLV(result); !errors.Is(err, sgp22.ErrUnexpectedTag) {
		t.Fatalf("failed enable with port: %v", err)
	}
}
