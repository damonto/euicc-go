package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

type slotBackend struct {
	testBackend
	slots    []int
	errSlots error
}

func (b *slotBackend) SelectableSlots(context.Context, app.Device) ([]int, error) {
	return b.slots, b.errSlots
}

func scanSlots(t *testing.T, slots []int, err error) (*model, *slotBackend) {
	t.Helper()
	device := app.Device{Driver: "qmi", Device: "/dev/test"}
	b := &slotBackend{
		testBackend: testBackend{devices: []app.Device{device}, card: &testCard{}},
		slots:       slots, errSlots: err,
	}
	m := newModel(t.Context(), b)
	t.Cleanup(m.cancel)
	drain(m, m.Init())
	return m, b
}

func TestSingleSelectableSlotUsesPhysicalID(t *testing.T) {
	m, b := scanSlots(t, []int{2}, nil)
	if m.screen != profilesScreen || b.target.Device != b.devices[0] || b.target.Slot != 2 {
		t.Fatalf("screen %v, opened %+v", m.screen, b.target)
	}
}

func TestSlotPickerUsesSparsePhysicalIDs(t *testing.T) {
	m, b := scanSlots(t, []int{2, 4}, nil)
	if m.screen != slotScreen || m.input != "2" || !strings.Contains(m.View().Content, "2, 4") {
		t.Fatal(m.View().Content)
	}
	m.input = "3"
	if m.nextPreview() != nil {
		t.Fatal("scheduled a preview for an unavailable slot")
	}
	drain(m, press(m, tea.KeyEnter))
	if m.screen != slotScreen || b.target.Driver != "" {
		t.Fatal("accepted an unavailable slot")
	}
	m.input = "4"
	drain(m, press(m, tea.KeyEnter))
	if b.target.Device != b.devices[0] || b.target.Slot != 4 {
		t.Fatalf("opened %+v", b.target)
	}
}

func TestNoSelectableSlots(t *testing.T) {
	m, b := scanSlots(t, nil, nil)
	if m.screen != devicesScreen || b.target.Driver != "" || !strings.Contains(m.notice, "No selectable SIM slots") {
		t.Fatal(m.View().Content)
	}
}

func TestUnavailableSlotInventoryAllowsManualSelection(t *testing.T) {
	m, b := scanSlots(t, nil, errors.New("slot status unavailable"))
	if m.screen != slotScreen || b.target.Driver != "" || m.input != "1" || !slices.Equal(m.slots, []int{1, 2, 3, 4, 5}) {
		t.Fatal(m.View().Content)
	}
}
