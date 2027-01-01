package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/sgp22"
	modemqmi "github.com/damonto/wwan-go/modem/qmi"
	"github.com/damonto/wwan-go/qcom"
	"github.com/damonto/wwan-go/qcom/idl/ctl"
	"github.com/damonto/wwan-go/qcom/idl/uim"
	"github.com/damonto/wwan-go/qcom/tlv"
)

type previewModem struct {
	slotStatus  []byte
	logicalSlot byte
	switched    bool
}

func TestPreviewErrorReportsDeadlineOnce(t *testing.T) {
	readErr := fmt.Errorf("read slots: %w", context.DeadlineExceeded)
	closeErr := errors.New("close reader failed")
	err := previewError(readErr, context.DeadlineExceeded, closeErr)
	if !errors.Is(err, readErr) || !errors.Is(err, closeErr) || err.Error() != readErr.Error()+"\n"+closeErr.Error() {
		t.Fatalf("preview error = %v, want read and close errors", err)
	}
	if err := previewError(nil, context.Canceled, closeErr); !errors.Is(err, context.Canceled) || !errors.Is(err, closeErr) {
		t.Fatalf("preview error = %v, want cancellation and close errors", err)
	}
}

func (m *previewModem) Close() error { return nil }

func (m *previewModem) Do(ctx context.Context, req qcom.Request) (qcom.Response, error) {
	resp := qcom.Response{TLVs: tlv.TLVs{tlv.Bytes(2, []byte{0, 0, 0, 0})}}
	switch req.MessageID {
	case ctl.MessageGetClientID:
		service, _ := tlv.Value(req.TLVs, 1)
		resp.TLVs = append(resp.TLVs, tlv.Bytes(1, []byte{service[0], 1}))
	case ctl.MessageReleaseClientID:
	case uim.MessageGetSlotsStatus:
		if m.slotStatus == nil {
			resp.TLVs = tlv.TLVs{tlv.Bytes(2, []byte{1, 0, byte(qcom.QMIErrorNotSupported), 0})}
		} else {
			resp.TLVs = append(resp.TLVs, tlv.Bytes(0x10, m.slotStatus))
		}
	case uim.MessageSwitchSlot:
		m.switched = true
		return qcom.Response{}, fmt.Errorf("unexpected slot switch")
	case uim.MessageOpenLogicalChannel:
		slot, _ := tlv.Value(req.TLVs, 1)
		if len(slot) != 1 {
			return qcom.Response{}, fmt.Errorf("missing logical slot")
		}
		m.logicalSlot = slot[0]
		resp.TLVs = append(resp.TLVs, tlv.Bytes(0x10, []byte{1}))
	default:
		return qcom.Response{}, fmt.Errorf("unexpected request %v", req.MessageID)
	}
	return resp, nil
}

func TestPreviewUsesOnlyReportedActiveSlot(t *testing.T) {
	// Slot 1 is mapped to logical slot 2. Slot 2 is inactive.
	status := []byte{2, 1, 0, 0, 0, 1, 0, 0, 0, 2, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	for _, tc := range []struct {
		name     string
		physical byte
		status   []byte
		logical  byte
	}{
		{"active mapping", 1, status, 2}, {"inactive", 2, status, 0}, {"unreported", 1, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modem := &previewModem{slotStatus: tc.status}
			client, err := qcom.NewClient(previewTransport{modem}, qcom.WithSlot(tc.physical))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			err = client.ActivateSlot(t.Context())
			if tc.logical != 0 {
				if err != nil {
					t.Fatal(err)
				}
				if _, err = client.OpenLogicalChannel(t.Context(), nil); err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("unexpected activation")
			}
			if modem.switched || modem.logicalSlot != tc.logical {
				t.Fatalf("switched=%v, logical=%v", modem.switched, modem.logicalSlot)
			}
		})
	}
}

func TestActiveProfilesKeepEnabledProfilesAndSlot(t *testing.T) {
	profiles := []Profile{
		{Name: "Dormant", State: sgp22.ProfileDisabled}, {Name: "Unknown", State: sgp22.ProfileStateUnknown},
		{Name: "Home", Nickname: "Personal", Provider: "Example", ICCID: "001", State: sgp22.ProfileEnabled},
		{Name: "Work", State: sgp22.ProfileEnabled},
	}
	active := activeProfiles(profiles, 2)
	if len(active) != 2 || active[0].Summary() != "Slot 2 · Personal · Home · Example · 001" || active[1].Slot != 2 || active[1].Name != "Work" {
		t.Fatalf("active profiles: %+v", active)
	}
}

func TestSelectableSlots(t *testing.T) {
	slots := []modemqmi.SIMSlot{
		{Index: 1, State: modemqmi.SIMStateAbsent, ICCID: "stale"},
		{Index: 2, Active: true},
		{Index: 3, State: modemqmi.SIMStateReady},
		{Index: 4, State: modemqmi.SIMStateReady, ICCID: "8901000000000000002"},
	}
	if got := selectableSlots(slots); !slices.Equal(got, []int{2, 4}) {
		t.Fatalf("selectable slots = %v, want [2 4]", got)
	}
	if got := selectableSlots(slots[:2]); !slices.Equal(got, []int{2}) {
		t.Fatalf("only selectable slot = %v, want [2]", got)
	}
}
