package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
)

func TestChooseDeviceShowsActiveProfiles(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	reader := app.Device{Driver: "ccid", Device: "Reader A"}
	modem := app.Device{Driver: "qmi", Device: "/dev/cdc-wdm3", Name: "Modem B"}
	m := newModel(t.Context(), nil)
	m.busy, m.devices = "", []app.Device{reader, modem}
	m.devicePreviews = map[app.Target]devicePreview{
		{Device: reader}:         {profiles: []app.ActiveProfile{{Name: "Travel", Nickname: "My line", Provider: "Carrier", ICCID: "89012345678901234567"}}},
		{Device: modem}:          {},
		{Device: modem, Slot: 1}: {},
		{Device: modem, Slot: 2}: {err: errors.New("card unavailable")},
	}
	body := strings.Join(m.devicePane(52, 20), "\n")
	for _, want := range []string{"Reader A", "Modem B", "/dev/cdc-wdm3", "My line", "Travel", "Carrier", "89012345678901234567", "No active profile"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q:\n%s", want, body)
		}
	}

	m.screen, m.target.Device, m.slots = slotScreen, modem, []int{1, 2, 3}
	for _, tt := range []struct{ input, want string }{
		{"1", "No active profile"}, {"2", "card unavailable"}, {"3", "Reading active profiles"},
	} {
		m.input = tt.input
		body = strings.Join(m.devicePane(52, 20), "\n")
		if !strings.Contains(body, tt.want) || strings.Contains(body, "Travel") {
			t.Errorf("slot %s:\n%s", tt.input, body)
		}
	}
	m.input = ""
	body = strings.Join(m.devicePane(52, 20), "\n")
	if strings.Contains(body, "active profile") {
		t.Errorf("empty slot shows profile state:\n%s", body)
	}
}

func TestRescanDiscardsOldDevicePreview(t *testing.T) {
	reader := app.Device{Driver: "ccid", Device: "Reader A"}
	modem := app.Device{Driver: "qmi", Device: "/dev/test"}
	m := newModel(t.Context(), &testBackend{devices: []app.Device{reader, modem}})
	defer m.cancel()
	m.version = lpa.V3
	_, old := m.Update(m.Init()())
	if old == nil {
		t.Fatal("no preview scheduled after discovery")
	}
	scan := m.discover()
	_, fresh := m.Update(scan())
	_, next := m.Update(old())
	if next != nil || len(m.devicePreviews) != 0 {
		t.Fatal("old preview revived after refresh")
	}
	first := fresh()
	_, second := m.Update(first)
	if second == nil {
		t.Fatal("second preview was not scheduled")
	}
	if _, next := m.Update(first); next != nil {
		t.Fatal("duplicate reply scheduled a concurrent preview")
	}
	drain(m, second)
	if len(m.devicePreviews) != 2 {
		t.Fatal("missing fresh previews")
	}
	for _, device := range m.devices {
		if _, ok := m.devicePreviews[app.Target{Device: device, Version: lpa.V3}]; !ok {
			t.Errorf("missing v3 preview for %s", device.DisplayName())
		}
	}
	if strings.Contains(strings.Join(m.devicePane(52, 20), "\n"), "Reading active profiles") {
		t.Error("completed previews still appear pending")
	}
}
