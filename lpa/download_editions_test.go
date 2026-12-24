package lpa

import (
	"bytes"
	"errors"
	"net/url"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func newLegacyDownloadFixture(t *testing.T, extendedDeviceInfo bool) *downloadFixture {
	t.Helper()
	f := newDownloadFixture(t)
	f.legacyServer = true
	// SGP.22 v2.5 §5.7.8. Only Info2 carries the RSP capability bits.
	octets := bertlv.Universal.Primitive(4)
	common := []*bertlv.TLV{
		value(primitive(2), []byte{2, 5, 0}),
		children(constructed(9), value(octets, make([]byte, 20))),
		children(constructed(10), value(octets, make([]byte, 20))),
	}
	data, err := children(constructed(32), common...).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	// Use long-form BER so a re-encoding of Info1 would change the ES9+ request.
	f.info1 = append([]byte{0xbf, 0x20, 0x81}, data[2:]...)
	rsp := []byte{7, 0x80}
	if extendedDeviceInfo {
		rsp = []byte{3, 0x88}
	}
	info2 := children(constructed(34), value(primitive(1), []byte{2, 3, 1}), common[0],
		value(primitive(3), []byte{1, 0, 0}), value(primitive(4), []byte{0x81, 1, 0, 0x82, 1, 1, 0x83, 1, 1}),
		value(primitive(5), []byte{6, 0x40}), value(primitive(8), rsp), common[1], common[2],
		value(octets, []byte{1, 1, 0}), value(bertlv.Universal.Primitive(12), []byte("SAS")))
	f.info2, err = info2.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestDownloadProfileNegotiatesCardEdition(t *testing.T) {
	for _, tc := range []struct {
		name             string
		legacy, extended bool
	}{
		{"v2.5", true, false},
		{"v2.5 with extensible DeviceInfo", true, true},
		{"v3.1", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *downloadFixture
			if tc.legacy {
				f = newLegacyDownloadFixture(t, tc.extended)
			} else {
				f = newDownloadFixture(t)
			}
			opts := f.options()
			opts.Device.IMEI = "356938035643809"
			opts.Device.TestMode = true
			opts.Device.Capabilities.Releases = map[sgp22.Capability][3]byte{sgp22.LTE: {1, 2, 3}, sgp22.NR5GC: {3, 0, 0}}
			ac := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, MatchingID: "ORDER"}
			result, err := f.client().DownloadProfile(t.Context(), ac, opts)
			if err != nil || result == nil || f.segments == 0 || f.notifications != 1 {
				t.Fatalf("result=%v segments=%d delivered=%d err=%v", result, f.segments, f.notifications, err)
			}
			if f.initRequests != 1 || f.info2Reads > 1 || (f.info2Reads == 1) != tc.legacy {
				t.Fatalf("initiateAuthentication=%d GetEuiccInfo2=%d", f.initRequests, f.info2Reads)
			}
			ctx := f.authAPDU.First(constructed(0))
			device := ctx.First(constructed(1))
			caps := device.First(constructed(1))
			if ctx.First(primitive(0)) == nil || string(ctx.First(primitive(0)).Value) != "ORDER" || caps.First(primitive(5)) == nil {
				t.Fatalf("missing basic authentication fields: %v", ctx)
			}
			if (ctx.First(constructed(3)) != nil) == tc.legacy {
				t.Fatalf("unexpected matchingIdSource for %s", tc.name)
			}
			if (caps.First(primitive(9)) != nil) != tc.extended {
				t.Fatalf("unexpected NR release for %s", tc.name)
			}
			if (device.First(primitive(4)) != nil) != tc.extended || (device.First(primitive(5)) != nil) != tc.extended {
				t.Fatalf("unexpected test mode or LPA capabilities: %v", device)
			}
			if !tc.extended && (caps.First(primitive(11)) != nil || caps.First(primitive(12)) != nil || caps.First(primitive(13)) != nil) {
				t.Fatalf("unadvertised DeviceInfo extensions: %v", device)
			}
			wantIMEI := []byte{0x53, 0x96, 0x83, 0x30, 0x65, 0x34, 0x08, 0xf9}
			if imei := device.First(primitive(2)); imei == nil || !bytes.Equal(imei.Value, wantIMEI) {
				t.Fatalf("IMEI: %v, want %x", imei, wantIMEI)
			}
		})
	}
}

func TestLegacyDownloadValidatesCardAndServerResponses(t *testing.T) {
	f := newLegacyDownloadFixture(t, false)
	f.cardPrepareFails = true
	_, err := f.download()
	var card *sgp22.CardOperationError
	if !errors.As(err, &card) || card.Code != 2 || f.requestedBPP || f.segments != 0 {
		t.Fatalf("card error: %v, requestedBPP=%v segments=%d", err, f.requestedBPP, f.segments)
	}

	f = newLegacyDownloadFixture(t, false)
	f.badSignature = true
	if _, err := f.download(); err == nil || f.initRequests != 1 || f.authAPDU != nil || f.requestedBPP {
		t.Fatalf("invalid signature accepted: %v", err)
	}
}

func TestDownloadWithLegacyServerAndV3Card(t *testing.T) {
	f := newDownloadFixture(t)
	f.legacyServer = true
	var info bertlv.TLV
	if err := info.UnmarshalBinary(f.info1); err != nil {
		t.Fatal(err)
	}
	keys := info.First(constructed(10))
	keys.Children = append(keys.Children, value(bertlv.Universal.Primitive(4), make([]byte, 20)))
	var err error
	f.info1, err = info.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	opts := f.options()
	opts.Device.IMEI = "356938035643809"
	ac := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, MatchingID: "ORDER"}
	result, err := f.client().DownloadProfile(t.Context(), ac, opts)
	if err != nil || result == nil || f.notifications != 1 || f.initRequests != 1 || f.info2Reads != 0 {
		t.Fatalf("result=%v notifications=%d initiate=%d info2=%d err=%v", result, f.notifications, f.initRequests, f.info2Reads, err)
	}
	ctx := f.authAPDU.First(constructed(0))
	device := ctx.First(constructed(1))
	if imei := device.First(primitive(2)); ctx.First(constructed(3)) != nil || imei == nil || !bytes.Equal(imei.Value, []byte{0x53, 0x96, 0x83, 0x30, 0x65, 0x34, 0x08, 0xf9}) {
		t.Fatalf("unexpected authentication context: %v", ctx)
	}
}

func TestDownloadRejectsInconsistentServerContext(t *testing.T) {
	t.Run("partial v3 context", func(t *testing.T) {
		f := newDownloadFixture(t)
		f.omitServerCaps = true
		if _, err := f.download(); err == nil || f.initRequests != 1 || f.authAPDU != nil {
			t.Fatalf("err=%v initiate=%d auth=%v", err, f.initRequests, f.authAPDU)
		}
	})
	t.Run("v3 context sent to legacy card", func(t *testing.T) {
		f := newLegacyDownloadFixture(t, true)
		f.legacyServer = false
		if _, err := f.download(); err == nil || f.initRequests != 1 || f.authAPDU != nil {
			t.Fatalf("err=%v initiate=%d auth=%v", err, f.initRequests, f.authAPDU)
		}
	})
}

func TestLegacyCardRejectsRPMBeforeCardAuthentication(t *testing.T) {
	f := newLegacyDownloadFixture(t, true)
	ac := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, MatchingID: "RPM"}
	_, err := f.client().RunRPM(t.Context(), ac, RPMOptions{Device: f.options().Device})
	if err == nil || f.authAPDU != nil || f.segments != 0 {
		t.Fatalf("err=%v auth=%v segments=%d", err, f.authAPDU, f.segments)
	}
}

func TestLegacyDownloadRejectsPendingRPM(t *testing.T) {
	f := newLegacyDownloadFixture(t, true)
	f.rpmAfterInstall = true
	if _, err := f.download(); err == nil || f.requestedBPP || f.initRequests != 1 || len(f.cancellations) != 1 || f.cancellations[0] != sgp22v3.CancelSessionReasonSessionAborted {
		t.Fatalf("err=%v requested BPP=%v initiate=%d cancellations=%v", err, f.requestedBPP, f.initRequests, f.cancellations)
	}
}

func TestDownloadWithoutV3CommonContextFields(t *testing.T) {
	f := newDownloadFixture(t)
	var info bertlv.TLV
	if err := info.UnmarshalBinary(f.info1); err != nil {
		t.Fatal(err)
	}
	// Keep the v3 card capabilities and clear only v3ObjectsInCtxParamsCASupport.
	caps := info.First(primitive(8))
	caps.Value[3] &^= 1
	var err error
	f.info1, err = info.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.download()
	if err != nil || result == nil || f.notifications != 1 || f.info2Reads != 0 || f.authAPDU.First(constructed(0)).First(constructed(3)) != nil {
		t.Fatalf("result=%v err=%v auth=%v", result, err, f.authAPDU)
	}
}

func TestLegacyDownloadRequiresCardCapabilities(t *testing.T) {
	f := newLegacyDownloadFixture(t, false)
	var info bertlv.TLV
	if err := info.UnmarshalBinary(f.info2); err != nil {
		t.Fatal(err)
	}
	info.Children = slices.DeleteFunc(info.Children, func(field *bertlv.TLV) bool { return field.Tag.Equal(primitive(8)) })
	var err error
	f.info2, err = info.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.download(); err == nil || f.initRequests != 0 {
		t.Fatalf("err=%v initiate=%d", err, f.initRequests)
	}
}
