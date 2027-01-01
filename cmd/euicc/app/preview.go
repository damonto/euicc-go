package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	euiccqcom "github.com/damonto/euicc-go/driver/qcom"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
	modemqmi "github.com/damonto/wwan-go/modem/qmi"
	"github.com/damonto/wwan-go/qcom"
	"github.com/damonto/wwan-go/qcom/idl/uim"
	"github.com/damonto/wwan-go/qcom/qmi"
)

type ActiveProfile struct {
	Slot     int    `json:"slot,omitempty"`
	Name     string `json:"name"`
	Nickname string `json:"nickname"`
	Provider string `json:"provider"`
	ICCID    string `json:"iccid"`
}

// Summary identifies a profile even when an operator supplies no display name.
func (p ActiveProfile) Summary() string {
	var parts []string
	if p.Slot > 0 {
		parts = append(parts, fmt.Sprintf("Slot %d", p.Slot))
	}
	for _, text := range []string{p.Nickname, p.Name, p.Provider, p.ICCID} {
		if text != "" && (len(parts) == 0 || parts[len(parts)-1] != text) {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " · ")
}

// PreviewProfiles reads a device for the chooser without switching a modem slot.
func (h Hardware) PreviewProfiles(ctx context.Context, target Target) ([]ActiveProfile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	allSlots := target.Driver == DriverQMI && target.Slot == 0
	target, err := target.WithSlot(target.Slot)
	if err != nil {
		return nil, err
	}
	if !allSlots {
		return h.previewSlot(ctx, target)
	}

	// Enumerate active physical slots first. Opening a card uses a fresh mapping
	// check because another modem client can change it after discovery.
	slots, err := readSIMSlots(ctx, target.Device)
	if err != nil {
		return nil, err
	}
	var profiles []ActiveProfile
	var failures []error
	for _, slot := range slots {
		if !slot.Active {
			continue
		}
		if err := ctx.Err(); err != nil {
			return profiles, err
		}
		target.Slot = int(slot.Index)
		found, err := h.previewSlot(ctx, target)
		profiles = append(profiles, found...)
		if err != nil {
			failures = append(failures, fmt.Errorf("slot %d: %w", target.Slot, err))
		}
	}
	return profiles, errors.Join(failures...)
}

// SelectableSlots returns physical slot numbers, preserving gaps in the inventory.
func (Hardware) SelectableSlots(ctx context.Context, device Device) ([]int, error) {
	slots, err := readSIMSlots(ctx, device)
	if err != nil {
		return nil, err
	}
	return selectableSlots(slots), nil
}

func selectableSlots(slots []modemqmi.SIMSlot) []int {
	var numbers []int
	for _, slot := range slots {
		// An inactive entry can be an empty placeholder in the firmware's table.
		if slot.Active || (slot.State != modemqmi.SIMStateAbsent && slot.ICCID != "") {
			numbers = append(numbers, int(slot.Index))
		}
	}
	return numbers
}

func readSIMSlots(ctx context.Context, device Device) ([]modemqmi.SIMSlot, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client, err := openPreviewModem(ctx, Target{Device: device, Slot: 1})
	if err != nil {
		return nil, err
	}
	modem := modemqmi.New(client, device.Device)
	slots, err := modem.SIMSlots(ctx)
	return slots, previewError(err, ctx.Err(), modem.Close())
}

func (h Hardware) previewSlot(ctx context.Context, target Target) ([]ActiveProfile, error) {
	var session Session
	var err error
	if target.Driver == DriverQMI {
		session, err = openQMIPreview(ctx, target)
	} else {
		session, err = h.Open(ctx, target)
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, previewError(nil, err, session.Close())
	}
	profiles, readErr := session.Profiles(ctx)
	return activeProfiles(profiles, target.Slot), previewError(readErr, ctx.Err(), session.Close())
}

func previewError(readErr, ctxErr, closeErr error) error {
	if errors.Is(readErr, ctxErr) || errors.Is(closeErr, ctxErr) {
		ctxErr = nil
	}
	return errors.Join(readErr, ctxErr, closeErr)
}

func activeProfiles(profiles []Profile, slot int) []ActiveProfile {
	var active []ActiveProfile
	for _, p := range profiles {
		if p.State == sgp22.ProfileEnabled {
			active = append(active, ActiveProfile{Slot: slot, Name: p.Name, Nickname: p.Nickname, Provider: p.Provider, ICCID: p.ICCID})
		}
	}
	return active
}

func openPreviewModem(ctx context.Context, target Target) (*qcom.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	transport, err := qmi.Open(ctx, qmi.WithAutoDetect(target.Device.Device))
	if err != nil {
		return nil, err
	}
	modem, err := qcom.NewClient(previewTransport{transport}, qcom.WithSlot(uint8(target.Slot)))
	if err != nil {
		return nil, errors.Join(err, transport.Close())
	}
	return modem, nil
}

func openQMIPreview(ctx context.Context, target Target) (Session, error) {
	modem, err := openPreviewModem(ctx, target)
	if err != nil {
		return nil, err
	}
	channel, err := euiccqcom.NewQMI(euiccqcom.WithClient(modem), euiccqcom.WithTimeout(5*time.Second))
	if err != nil {
		return nil, errors.Join(err, modem.Close())
	}
	client, err := lpa.New(ctx, &lpa.Options{Channel: channel, Version: target.Version})
	if err != nil {
		return nil, errors.Join(err, channel.Disconnect())
	}
	return &cardSession{client: client, target: target}, nil
}

// The QMI driver's Connect resolves the physical-to-logical slot mapping and
// switches an inactive slot. Reject the switch at the transport boundary so a
// concurrent change to the slot mapping cannot cause a preview to switch it.
type previewTransport struct{ qcom.Transport }

func (t previewTransport) Do(ctx context.Context, req qcom.Request) (qcom.Response, error) {
	if req.Service == uim.Service && req.MessageID == uim.MessageSwitchSlot {
		return qcom.Response{}, errors.New("physical slot is inactive")
	}
	resp, err := t.Transport.Do(ctx, req)
	if req.Service == uim.Service && req.MessageID == uim.MessageGetSlotsStatus {
		// ActivateSlot defaults to logical slot 1 on NotSupported. A preview
		// must not attribute that slot's profiles to another physical slot.
		if errors.Is(err, qcom.QMIErrorNotSupported) || errors.Is(qcom.ResultError(resp.TLVs), qcom.QMIErrorNotSupported) {
			return qcom.Response{}, errors.New("modem does not report physical slot mappings")
		}
	}
	return resp, err
}
