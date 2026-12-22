package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/lpa"
	sgp22 "github.com/damonto/euicc-go/v2"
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

func TestResolve(t *testing.T) {
	reader := Device{Driver: "ccid", Device: "my reader"}
	modem := Device{Driver: "qmi", Device: "/dev/modem"}
	devices := []Device{reader, modem}
	partial := errors.New("enumeration unavailable")
	for _, tt := range []struct {
		name           string
		devices        []Device
		enumerationErr error
		driver, device string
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
	requests []*sgp22.ProfileOperationRequest
}

func (card *switchCard) Transmit(request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	req := request.(*sgp22.ProfileOperationRequest)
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
	if err := s.Enable(iccid); err != nil {
		t.Fatal(err)
	}
	if err := s.Disable(iccid); err != nil {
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
