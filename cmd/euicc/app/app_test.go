package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
	"github.com/damonto/wwan-go/modem"
)

func TestDeviceDisplayName(t *testing.T) {
	dir := t.TempDir()
	usb := modem.Device{Bus: modem.BusUSB, PhysicalPath: dir}
	d := Device{Driver: "qmi", Device: "/dev/cdc-wdm0", Name: modemName(usb)}
	if got := d.DisplayName(); got != d.Device {
		t.Fatalf("unnamed control port displayed as %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "product"), []byte("Mobile Broadband Modem\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d.Name = modemName(usb)
	if got := d.DisplayName(); got != "Mobile Broadband Modem" {
		t.Fatalf("USB product displayed as %q", got)
	}
	target, err := Resolve([]Device{d}, nil, "", d.Device, 0)
	if err != nil || target.Device != d {
		t.Fatalf("resolve control port: %+v, %v", target, err)
	}
}

func TestWithSlotPreservesConnectionSettings(t *testing.T) {
	target := Target{Device: Device{Driver: "qmi", Device: "/dev/test"}, Version: lpa.V3}
	got, err := target.WithSlot(0)
	if err != nil || got.Version != lpa.V3 || got.Slot != 1 || target.Slot != 0 {
		t.Fatalf("default QMI slot = %+v, original %+v, err %v", got, target, err)
	}
	reader := Target{Device: Device{Driver: "ccid", Device: "Reader"}, Version: lpa.V3, MEP: iso7816.MEPB, Port: new(uint8(1))}
	if got, err := reader.WithSlot(0); err != nil || got != reader {
		t.Fatalf("reader settings changed: %+v, err %v", got, err)
	}
}

func TestResolve(t *testing.T) {
	reader := Device{Driver: "ccid", Device: "my reader"}
	modem := Device{Driver: "qmi", Device: "/dev/modem"}
	devices := []Device{reader, modem}
	partial := errors.New("enumeration unavailable")
	for _, tt := range []struct {
		name           string
		devices        []Device
		enumerationErr error
		driver         Driver
		device         string
		slot           int
		want           Target
		wantError      bool
	}{
		{name: "missing", wantError: true},
		{name: "single", devices: []Device{reader}, want: Target{Device: reader}},
		{name: "ambiguous", devices: devices, wantError: true},
		{name: "unique name", devices: devices, device: modem.Device, want: Target{Device: modem, Slot: 1}},
		{name: "same name", devices: []Device{reader, {Driver: "qmi", Device: reader.Device}}, device: reader.Device, wantError: true},
		{name: "driver filter", devices: devices, driver: "ccid", want: Target{Device: reader}},
		{name: "incomplete", devices: []Device{modem}, enumerationErr: partial, wantError: true},
		{name: "manual", enumerationErr: partial, driver: "qmi", device: modem.Device, slot: 5, want: Target{Device: modem, Slot: 5}},
		{name: "invalid slot", driver: "qmi", device: modem.Device, slot: 6, wantError: true},
		{name: "slot on PC/SC", devices: devices, device: reader.Device, slot: 1, wantError: true},
		{name: "bad driver", driver: "other", device: "target", wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(tt.devices, tt.enumerationErr, tt.driver, tt.device, tt.slot)
			if (err != nil) != tt.wantError || got != tt.want {
				t.Fatalf("Resolve() = %+v, %v; want %+v, error=%t", got, err, tt.want, tt.wantError)
			}
		})
	}
}

type switchCard struct {
	sgp22.Transmitter
	requests []*sgp22v3.ProfileOperationRequest
}

func (card *switchCard) Transmit(ctx context.Context, request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	req := request.(*sgp22v3.ProfileOperationRequest)
	card.requests = append(card.requests, req)
	return response.UnmarshalBERTLV(bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(uint64(req.Operation)),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), []byte{0}),
	))
}

func TestSwitchRequestsRefreshWithSelectedICCID(t *testing.T) {
	const iccid = "8944476500001224158"
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		t.Fatal(err)
	}
	card := &switchCard{}
	s := &cardSession{client: &lpa.Client{APDU: card}}
	if _, err := s.Switch(t.Context(), iccid, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Switch(t.Context(), iccid, false); err != nil {
		t.Fatal(err)
	}
	if len(card.requests) != 2 {
		t.Fatalf("sent %d requests", len(card.requests))
	}
	for i, op := range []sgp22.ProfileOperation{sgp22.EnableProfile, sgp22.DisableProfile} {
		req := card.requests[i]
		if !req.Refresh || req.Operation != op || !req.Identifier.Tag.Equal(sgp22.TagICCID) || !bytes.Equal(req.Identifier.Value, id) {
			t.Errorf("request %d = %+v", i, req)
		}
	}
}

func TestProfileSwitchPortAssignment(t *testing.T) {
	const id = "8944476500001224158"
	for _, tc := range []struct {
		mode          iso7816.MEPMode
		port, command int
		wantTarget    bool
	}{
		{iso7816.MEPA1, 1, 1, true}, {iso7816.MEPA2, -1, 2, false}, {iso7816.MEPB, 0, 0, false},
	} {
		t.Run(tc.mode.String(), func(t *testing.T) {
			target, err := (Target{Device: Device{Driver: "ccid", Device: "Reader"}}).WithPort(tc.mode, tc.port)
			if err != nil {
				t.Fatal(err)
			}
			card := &portSwitchCard{mode: target.MEP}
			if target.MEP == iso7816.MEPA2 {
				card.assigned = byte(tc.command)
			}
			session := &cardSession{client: &lpa.Client{APDU: card}, target: target}
			port, err := session.Switch(t.Context(), id, true)
			if err != nil || port == nil || int(*port) != tc.command {
				t.Fatalf("returned port %v, err %v", port, err)
			}
			if (card.req.TargetPort != nil) != tc.wantTarget || (card.req.TargetPort != nil && int(*card.req.TargetPort) != tc.port) || (card.req.Refresh && tc.mode == iso7816.MEPA2) {
				t.Fatalf("bad port or refresh: %+v", card.req)
			}
		})
	}
}

func TestUnexpectedAssignedPort(t *testing.T) {
	card := &portSwitchCard{mode: iso7816.SEP, assigned: 1}
	session := &cardSession{client: &lpa.Client{APDU: card}}
	port, err := session.Switch(t.Context(), "8944476500001224158", true)
	if port != nil || !errors.Is(err, lpa.ErrStateUncertain) {
		t.Fatalf("port = %v, err = %v", port, err)
	}
}

type portSwitchCard struct {
	mode iso7816.MEPMode
	sgp22.Transmitter
	assigned byte
	req      *sgp22v3.ProfileOperationRequest
}

func (c *portSwitchCard) Transmit(ctx context.Context, req bertlv.Marshaler, out bertlv.Unmarshaler) error {
	c.req = req.(*sgp22v3.ProfileOperationRequest)
	children := []*bertlv.TLV{bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), []byte{0})}
	if c.assigned != 0 {
		children = append(children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), []byte{c.assigned}))
	}
	return out.UnmarshalBERTLV(bertlv.NewChildren(bertlv.ContextSpecific.Constructed(uint64(c.req.Operation)), children...))
}

func (c *portSwitchCard) PortConfiguration() (iso7816.MEPMode, byte, byte) { return c.mode, 2, 0 }
