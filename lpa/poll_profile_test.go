package lpa

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type profilePollingFixture struct {
	*rpmFixture
	id      sgp22.ICCID
	address string
	key     []byte
}

func (f *profilePollingFixture) Transmit(ctx context.Context, request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	switch r := request.(type) {
	case *sgp22v3.ProfileInfoListRequest:
		if r.SearchCriteria == nil || !bytes.Equal(r.SearchCriteria.Value, f.id) || !slices.ContainsFunc(r.Tags, sgp22v3.TagRPMConfiguration.Equal) {
			return errors.New("missing selected profile or RPM metadata tag")
		}
		config := children(sgp22v3.TagRPMConfiguration, children(constructed(0), children(sequence, value(primitive(0), []byte{42, 3}))), value(primitive(1), []byte(f.address)), value(primitive(2), f.key), value(primitive(3), []byte{42, 3}))
		entry := children(bertlv.Private.Constructed(3), value(sgp22.TagICCID, f.id), config)
		return response.UnmarshalBERTLV(children(constructed(45), children(constructed(0), entry)))
	case *sgp22v3.AuthenticateServerRequest:
		if len(r.MatchingID) != 0 && (r.MatchingIDSource == nil || !r.MatchingIDSource.Tag.Equal(primitive(2)) || !bytes.Equal(r.MatchingIDSource.Value, []byte{42, 3})) {
			return errors.New("discovery event lost its signed issuer OID")
		}
		if r.Operation != sgp22v3.OperationRPM || !bytes.Equal(r.ICCID, f.id) {
			return errors.New("authentication did not bind the selected ICCID and RPM operation")
		}
	}
	return f.rpmFixture.Transmit(ctx, request, response)
}

func (f *profilePollingFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "dp.example" {
		return f.rpmFixture.RoundTrip(req)
	}
	return f.downloadFixture.RoundTrip(req)
}

func TestPollProfile(t *testing.T) {
	for _, tc := range []struct {
		host        string
		key         byte
		wantIDs     []string
		wantSources []uint64
	}{
		{"dp.example", 0, []string{""}, []uint64{0}},
		{"ds.example", 0, []string{"", "ALT", "DOWNLOAD"}, []uint64{0, 2, 2}},
		{"dp.example", 2, nil, nil},
	} {
		f := &profilePollingFixture{rpmFixture: &rpmFixture{downloadFixture: newDownloadFixture(t)}, address: tc.host, key: bytes.Repeat([]byte{tc.key}, 20)}
		f.id, _ = sgp22.NewICCID("8944476500001224158")
		advertiseRPMRoots(t, f.downloadFixture)
		f.cascade = true
		f.eventType = 2
		c := f.client()
		c.APDU, c.HTTP.Client.Transport = f, f
		result, err := c.PollProfile(t.Context(), f.id, f.options().Device, RPMOptions{Confirm: func(context.Context, []RPMCommand) error { return nil }})
		if (err != nil) != (tc.key != 0) || (tc.key == 0 && len(result) != 1) || f.pinnedRequests != len(tc.wantIDs) || !slices.Equal(f.matchingIDs, tc.wantIDs) || !slices.Equal(f.matchingSources, tc.wantSources) {
			t.Fatalf("host=%s key=%d err=%v results=%d sources=%v ids=%v pins=%d", tc.host, tc.key, err, len(result), f.matchingSources, f.matchingIDs, f.pinnedRequests)
		}
	}
}
