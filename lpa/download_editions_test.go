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

func newV2DownloadFixture(t *testing.T, extendedDeviceInfo bool) *downloadFixture {
	t.Helper()
	f := newDownloadFixture(t)
	f.version, f.serverVersion = V2, V2
	// SGP.22 v2.5 §5.7.8. Only Info2 carries the RSP capability bits.
	octets := bertlv.Universal.Primitive(4)
	common := []*bertlv.TLV{
		value(primitive(2), []byte{2, 5, 0}),
		children(constructed(9), value(octets, make([]byte, 20))),
		children(constructed(10), value(octets, bytes.Repeat([]byte{2}, 20))),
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

func TestDownloadUsesConfiguredVersion(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		version, card, server Version
		extended              bool
	}{
		{"v2 with v2.5 card", V2, V2, V2, false},
		{"v2 with extensible v2.5 card", V2, V2, V2, true},
		{"v2 with v3.1 card and v2 server", V2, V3, V2, true},
		{"v2 with v3.1 card and v3 server", V2, V3, V3, true},
		{"v3 with v2.5 card", V3, V2, V2, false},
		{"v3 with extensible v2.5 card", V3, V2, V2, true},
		{"v3 with v3.1 card and v2 server", V3, V3, V2, true},
		{"v3 with v3.1 card and v3 server", V3, V3, V3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *downloadFixture
			if tc.card == V2 {
				f = newV2DownloadFixture(t, tc.extended)
			} else {
				f = newDownloadFixture(t)
			}
			f.version, f.serverVersion = tc.version, tc.server
			f.omitStapling = tc.version == V2
			opts := f.options()
			opts.Device.IMEI = "356938035643809"
			opts.Device.TestMode = true
			opts.Device.Capabilities.Releases = map[sgp22.Capability][3]byte{sgp22.LTE: {1, 2, 3}, sgp22.NR5GC: {3, 0, 0}}
			opts.Device.Capabilities.NAI = &[3]byte{1, 0, 0}
			ac := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, MatchingID: "ORDER"}
			result, err := f.client().DownloadProfile(t.Context(), ac, opts)
			if err != nil || result == nil || f.segments == 0 || f.notifications != 1 {
				t.Fatalf("result=%v segments=%d delivered=%d err=%v", result, f.segments, f.notifications, err)
			}
			if f.initRequests != 1 || f.info2Reads > 1 || (f.info2Reads == 1) != (tc.card == V2) {
				t.Fatalf("initiateAuthentication=%d GetEuiccInfo2=%d", f.initRequests, f.info2Reads)
			}
			ctx := f.authAPDU.First(constructed(0))
			device := ctx.First(constructed(1))
			caps := device.First(constructed(1))
			if ctx.First(primitive(0)) == nil || string(ctx.First(primitive(0)).Value) != "ORDER" || caps.First(primitive(5)) == nil {
				t.Fatalf("missing basic authentication fields: %v", ctx)
			}
			if (ctx.First(constructed(3)) != nil) != (tc.version == V3 && tc.card == V3 && tc.server == V3) {
				t.Fatalf("unexpected matchingIdSource for %s", tc.name)
			}
			if (caps.First(primitive(9)) != nil) != tc.extended || (caps.First(constructed(14)) != nil) != tc.extended {
				t.Fatalf("unexpected NR or NAI support for %s", tc.name)
			}
			wantV3 := tc.version == V3 && tc.extended
			if (device.First(primitive(4)) != nil) != wantV3 || (device.First(primitive(5)) != nil) != wantV3 {
				t.Fatalf("unexpected test mode or LPA capabilities: %v", device)
			}
			for _, tag := range []uint64{11, 12, 13} {
				if (caps.First(primitive(tag)) != nil) != wantV3 {
					t.Fatalf("unexpected presence of terminal capability %d: %v", tag, caps)
				}
			}
			wantIMEI := []byte{0x53, 0x96, 0x83, 0x30, 0x65, 0x34, 0x08, 0xf9}
			if tc.version == V2 {
				wantIMEI[7] = 0x9f
			}
			if imei := device.First(primitive(2)); imei == nil || !bytes.Equal(imei.Value, wantIMEI) {
				t.Fatalf("IMEI: %v, want %x", imei, wantIMEI)
			}
		})
	}
}

func TestV2DownloadValidatesCardAndServerResponses(t *testing.T) {
	f := newV2DownloadFixture(t, false)
	f.cardPrepareFails = true
	_, err := f.download()
	var card *sgp22.CardOperationError
	if !errors.As(err, &card) || card.Code != 2 || f.requestedBPP || f.segments != 0 {
		t.Fatalf("card error: %v, requestedBPP=%v segments=%d", err, f.requestedBPP, f.segments)
	}

	f = newV2DownloadFixture(t, false)
	f.badSignature = true
	if _, err := f.download(); err == nil || f.initRequests != 1 || f.authAPDU != nil || f.requestedBPP {
		t.Fatalf("invalid signature accepted: %v", err)
	}

	f = newV2DownloadFixture(t, true)
	f.unexpectedCRL = true
	if _, err := f.download(); err == nil || f.authAPDU != nil {
		t.Fatalf("unexpected v3 CRL in v2 initiation: %v", err)
	}

	f = newV2DownloadFixture(t, true)
	f.badSigned2DER = true
	if _, err := f.download(); err == nil || f.requestedBPP || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22v3.CancelSessionReasonSessionAborted}) {
		t.Fatalf("noncanonical signed response: err=%v cancellations=%v", err, f.cancellations)
	}
}

func TestV2AuthenticationPreservesCallerRequest(t *testing.T) {
	f := newV2DownloadFixture(t, false)
	client := f.client()
	address := &url.URL{Scheme: "https", Host: "dp.example"}
	device := DeviceInfo{IMEI: "356938035643809", Capabilities: sgp22.DeviceCapabilities{
		Releases: map[sgp22.Capability][3]byte{sgp22.NR5GC: {3, 0, 0}},
	}}
	req, err := client.authenticationRequest(t.Context(), address, "", "", device, "")
	if err != nil {
		t.Fatal(err)
	}
	original := bytes.Clone(req.IMEI)
	resp, err := req.authenticate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if req.LPARSPCapability != nil || resp.serverCaps != nil || !slices.Equal(resp.cardCaps, req.session.cardCaps) {
		t.Fatal("unexpected v2 session capabilities")
	}
	if _, ok := req.Capabilities.Releases[sgp22.NR5GC]; !ok || !bytes.Equal(req.IMEI, original) {
		t.Fatal("v2 encoding modified the caller's request")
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
	t.Run("v3 context sent to v2 card", func(t *testing.T) {
		f := newV2DownloadFixture(t, true)
		f.version, f.serverVersion = V3, V3
		f.omitStapling = true
		if _, err := f.download(); err == nil || f.initRequests != 1 || f.authAPDU != nil {
			t.Fatalf("err=%v initiate=%d auth=%v", err, f.initRequests, f.authAPDU)
		}
	})
}

func TestV3ClientRejectsRPMWithoutServerContext(t *testing.T) {
	f := newV2DownloadFixture(t, true)
	f.version = V3
	ac := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, MatchingID: "RPM"}
	_, err := f.client().RunRPM(t.Context(), ac, f.options().Device, RPMOptions{})
	if err == nil || f.initRequests != 1 || f.authAPDU != nil || f.segments != 0 {
		t.Fatalf("err=%v auth=%v segments=%d", err, f.authAPDU, f.segments)
	}
}

func TestV2RejectsV3OperationsBeforeIO(t *testing.T) {
	// A zero-value client has no card or HTTP transport to call.
	var c Client
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrV3Required) {
			t.Errorf("got %v, want ErrV3Required", err)
		}
	}
	_, err := c.ProcessEvent(ctx, sgp22.EventEntry{EventID: "event", EventType: 1}, &DownloadOptions{})
	check(err)
	_, err = c.RunRPM(ctx, nil, DeviceInfo{}, RPMOptions{})
	check(err)
	_, err = c.PollProfile(ctx, nil, DeviceInfo{}, RPMOptions{})
	check(err)
	_, err = c.TransferProfile(ctx, nil, TransferOptions{})
	check(err)
	_, err = c.RecoverProfile(ctx, nil, nil, nil)
	check(err)

	notification, err := children(constructed(99), children(constructed(47)), signature()).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	ac := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, DeleteNotificationForDC: notification}
	_, err = c.DownloadProfile(ctx, ac, &DownloadOptions{})
	check(err)
}

func TestV2DownloadWithRPMOptions(t *testing.T) {
	f := newV2DownloadFixture(t, true)
	opts := f.options()
	opts.RPM = &RPMOptions{}
	result, err := f.client().DownloadProfile(t.Context(), nil, opts)
	if err != nil || result == nil || result.Installation == nil || len(result.RPM) != 0 || f.notifications != 1 {
		t.Fatalf("result=%v notifications=%d err=%v", result, f.notifications, err)
	}
}

func TestV2CascadedDiscovery(t *testing.T) {
	f := newV2DownloadFixture(t, true)
	f.cascade, f.unsignedEvent = true, true
	client, opts := f.client(), f.options()
	address := &url.URL{Scheme: "https", Host: "root.example"}
	events, err := client.Discovery(t.Context(), address, opts.Device, "")
	if err != nil || len(events) != 1 || events[0].EventID != "ALT" || events[0].Address != "alt.example" || events[0].EventType != 0 {
		t.Fatalf("root events=%v err=%v", events, err)
	}
	result, err := client.ProcessEvent(t.Context(), events[0], opts)
	if err != nil || result == nil || result.Installation != nil || len(result.Events) != 1 || f.requestedBPP {
		t.Fatalf("cascade events=%v result=%v err=%v", events, result, err)
	}
	result, err = client.ProcessEvent(t.Context(), result.Events[0], opts)
	if err != nil || result == nil || !result.Installed || result.Events != nil || !slices.Equal(f.matchingIDs, []string{"", "ALT", "DOWNLOAD"}) {
		t.Fatalf("result=%v matching IDs=%v err=%v", result, f.matchingIDs, err)
	}
}

func TestV2DownloadAcceptsLegacyIMEI(t *testing.T) {
	f := newV2DownloadFixture(t, true)
	opts := f.options()
	opts.Device = DeviceInfo{IMEI: "356938035643808"}
	receipt, err := f.client().DownloadProfile(t.Context(), nil, opts)
	if err != nil || receipt == nil {
		t.Fatalf("v2 download receipt=%v err=%v", receipt, err)
	}
	encoded := f.authAPDU.Select(constructed(0), constructed(1), primitive(2))
	want := []byte{0x53, 0x96, 0x83, 0x30, 0x65, 0x34, 0x08, 0x8f}
	if encoded == nil || !bytes.Equal(encoded.Value, want) {
		t.Fatalf("v2 IMEI = %v, want %x", encoded, want)
	}
	if _, err := opts.Device.identifier(V3); err == nil {
		t.Fatal("v3 accepted an incorrect IMEI check digit")
	}
}

func TestV2DiscoveryEventResponse(t *testing.T) {
	for _, tc := range []struct {
		name      string
		edit      func(map[string]any)
		wantCount int
		wantError bool
	}{
		{"empty list", func(reply map[string]any) { reply["eventEntries"] = []sgp22.DiscoveryRecord{} }, 0, false},
		{"v2 record with an extra field", func(reply map[string]any) {
			reply["eventEntries"] = []map[string]any{{
				"eventId": "event", "rspServerAddress": "dp.example", "eventType": "vendor extension",
			}}
		}, 1, false},
		{"wrong transaction", func(reply map[string]any) { reply["transactionId"] = "02" }, 0, true},
		{"missing list", func(reply map[string]any) { delete(reply, "eventEntries") }, 0, true},
		{"missing event ID", func(reply map[string]any) {
			reply["eventEntries"] = []sgp22.EventEntry{{Address: "dp.example"}}
		}, 0, true},
		{"invalid address", func(reply map[string]any) {
			reply["eventEntries"] = []sgp22.EventEntry{{EventID: "event", Address: "dp.example/path"}}
		}, 0, true},
		{"mixed response", func(reply map[string]any) { reply["smdsSignature2"] = signature() }, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newV2DownloadFixture(t, true)
			f.cascade, f.unsignedEvent, f.editEventReply = true, true, tc.edit
			address := &url.URL{Scheme: "https", Host: "root.example"}
			events, err := f.client().Discovery(t.Context(), address, f.options().Device, "")
			if tc.wantError {
				if err == nil || events != nil || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonUndefined}) {
					t.Fatalf("events=%v err=%v cancel=%v", events, err, f.cancellations)
				}
			} else if err != nil || events == nil || len(events) != tc.wantCount {
				t.Fatalf("events=%v err=%v", events, err)
			} else if len(events) == 1 && (events[0].EventID != "event" || events[0].Address != "dp.example" || events[0].EventType != 0) {
				t.Fatalf("unexpected v2 event: %+v", events[0])
			}
		})
	}
}

func TestV2DownloadRejectsDiscoveryResponse(t *testing.T) {
	f := newV2DownloadFixture(t, true)
	f.cascade, f.unsignedEvent = true, true
	code := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "root.example"}}
	result, err := f.client().DownloadProfile(t.Context(), code, f.options())
	if err == nil || result != nil || f.requestedBPP {
		t.Fatalf("result=%v requestedBPP=%v err=%v", result, f.requestedBPP, err)
	}
}

func TestV2OnV3CardKeepsV2CancellationReasons(t *testing.T) {
	f := newDownloadFixture(t)
	f.version, f.omitStapling = V2, true
	f.metadata.Children = append(f.metadata.Children, children(constructed(28)))
	if _, err := f.download(); err == nil || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonUndefined}) || f.cancelReports != 1 || f.requestedBPP {
		t.Fatalf("err=%v cancellations=%v reports=%d BPP=%v", err, f.cancellations, f.cancelReports, f.requestedBPP)
	}
}

func TestV2DownloadRejectsPendingRPM(t *testing.T) {
	f := newV2DownloadFixture(t, true)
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

func TestAuthenticateClientRequiresCommonContextForICCID(t *testing.T) {
	f := newDownloadFixture(t)
	client := f.client()
	address := &url.URL{Scheme: "https", Host: "dp.example"}
	req, err := client.authenticationRequest(t.Context(), address, "", "", f.options().Device, "")
	if err != nil {
		t.Fatal(err)
	}
	req.session.cardCaps[sgp22v3.RSPCommonAuthenticationV3] = false
	req.ICCID = make(sgp22.ICCID, 10)
	if _, err := req.authenticate(t.Context()); err == nil || f.authAPDU != nil {
		t.Fatalf("ICCID sent without common authentication support: err=%v auth=%v", err, f.authAPDU)
	}
}

func TestV2DownloadRequiresCardCapabilities(t *testing.T) {
	f := newV2DownloadFixture(t, false)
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
