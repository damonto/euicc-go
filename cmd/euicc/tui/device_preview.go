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

// Device and profile previews each allow one outstanding read. A late or
// duplicate reply must never complete the next read.
type previewRequest struct {
	epoch  uint64
	cancel context.CancelFunc
}

func (r *previewRequest) pending() bool { return r.cancel != nil }

func (r *previewRequest) start(parent context.Context) (context.Context, uint64) {
	ctx, cancel := context.WithCancel(parent)
	r.epoch++
	r.cancel = cancel
	return ctx, r.epoch
}

func (r *previewRequest) stop() {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
}

func (r *previewRequest) finish(epoch uint64) bool {
	if r.cancel == nil || r.epoch != epoch {
		return false
	}
	r.stop()
	return true
}

// Probe one device at a time, starting with the highlighted row. Results arrive
// independently of foreground UI commands and are discarded after a rescan.
func (m *model) nextPreview() tea.Cmd {
	if m.busy != "" || m.deviceProbe.pending() || m.quitting {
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
	ctx, epoch := m.deviceProbe.start(m.ctx)
	c := m.conn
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
