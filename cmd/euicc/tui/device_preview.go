package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

type devicePreview struct {
	profiles []app.ActiveProfile
	err      error
}

type previewResult struct {
	epoch   uint64
	target  app.Target
	preview devicePreview
}

func (m *model) previewTarget(d app.Device, slot int) app.Target {
	return app.Target{Device: d, Slot: slot, Version: m.version}
}

func (m *model) stopPreviews() {
	if m.previewCancel != nil {
		m.previewCancel()
		m.previewCancel = nil
	}
	m.previewPending = false
	m.previewEpoch++
}

// Probe one device at a time, starting with the highlighted row. Results arrive
// independently of foreground UI commands and are discarded after a rescan.
func (m *model) nextPreview() tea.Cmd {
	if m.busy != "" || m.previewPending || m.quitting {
		return nil
	}
	var target app.Target
	switch m.screen {
	case devicesScreen:
		for offset := range len(m.devices) {
			d := m.devices[(m.cursor+offset)%len(m.devices)]
			candidate := m.previewTarget(d, 0)
			if _, done := m.devicePreviews[candidate]; !done {
				target = candidate
				break
			}
		}
	case slotScreen:
		slot, ok := m.inputSlot()
		if !ok {
			return nil
		}
		target = m.previewTarget(m.target.Device, slot)
	default:
		return nil
	}
	if _, done := m.devicePreviews[target]; target.Device.Device == "" || done {
		return nil
	}
	if m.previewCancel != nil {
		m.previewCancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.previewCancel, m.previewPending = cancel, true
	epoch, c := m.previewEpoch, m.conn
	return func() tea.Msg {
		c.mu.Lock()
		defer c.mu.Unlock()
		msg := previewResult{target: target, epoch: epoch}
		if ctx.Err() != nil || c.closed || c.card != nil {
			return msg
		}
		msg.preview.profiles, msg.preview.err = c.backend.PreviewProfiles(ctx, target)
		return msg
	}
}
