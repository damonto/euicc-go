package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

type inspectorReply struct {
	id      string
	epoch   uint64
	profile app.Profile
	err     error
}

type profileInspector struct {
	epoch         uint64
	pending       bool
	cancel        context.CancelFunc
	result        inspectorReply
	selected      string
	offset, width int
	lines         []string
}

func inspectorFits(width, height int) bool { return width >= 68 && height >= 5 }

func (ins *profileInspector) reset() {
	if ins.cancel != nil {
		ins.cancel()
	}
	*ins = profileInspector{epoch: ins.epoch + 1}
}

func (ins *profileInspector) receive(r inspectorReply) {
	if ins.epoch != r.epoch {
		return
	}
	ins.pending = false
	ins.cancel()
	ins.cancel = nil
	ins.result = r
	ins.lines = nil
}

func (m *model) syncInspector() tea.Cmd {
	if m.screen != profilesScreen || m.busy != "" || m.install != nil || m.stale || m.quitting || m.actionsOpen {
		return nil
	}
	_, width, height, _, _ := m.frame()
	if m.filter != "" {
		height--
	}
	rows := m.visible()
	if !inspectorFits(width, height) || m.cursor < 0 || m.cursor >= len(rows) {
		return nil
	}
	selected := rows[m.cursor].ICCID
	ins := &m.inspector
	if ins.selected != selected {
		ins.selected = selected
		ins.offset = 0
		ins.lines = nil
	}
	if selected == "" || ins.pending || ins.result.id == selected {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	ins.cancel, ins.pending = cancel, true
	epoch, conn := ins.epoch, m.conn
	return func() tea.Msg {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		r := inspectorReply{id: selected, epoch: epoch}
		if err := ctx.Err(); err != nil {
			r.err = err
			return r
		}
		if conn.closed || conn.card == nil {
			r.err = fmt.Errorf("session closed")
			return r
		}
		r.profile, r.err = conn.card.Profile(ctx, selected)
		return r
	}
}

func (m *model) inspectorPane(selected app.Profile, width, height int) []string {
	ins := &m.inspector
	p := selected
	status := "Reading details…"
	if r := ins.result; r.id != "" && r.id == selected.ICCID {
		if r.err == nil {
			p = r.profile
			status = ""
		} else {
			status = "Details unavailable: " + clean(r.err.Error())
		}
	}
	lines := ins.lines
	if lines == nil || ins.selected != selected.ICCID || ins.width != width {
		lines = nil
		if status != "" {
			lines = append(lines, m.paint(styleMuted, status))
		}
		for _, field := range app.ProfileFields(p) {
			lines = append(lines, m.field(field.Label, field.Value, width)...)
		}
		if ins.selected == selected.ICCID {
			ins.lines, ins.width = lines, width
		}
	}
	room := max(1, height-1)
	first, last := infoWindow(len(lines), room, ins.offset)
	page := []string{m.paint(styleAccent, "Selected profile")}
	page = append(page, lines[first:last]...)
	if len(lines) > room && room > 1 {
		page = append(page, m.paint(styleMuted, fmt.Sprintf("PgUp/PgDn  %d–%d / %d", first+1, last, len(lines))))
	}
	return page
}

func (m *model) pageInspector(key rune) {
	_, width, height, _, _ := m.frame()
	if m.filter != "" {
		height--
	}
	if !inspectorFits(width, height) {
		return
	}
	ins := &m.inspector
	room := height - 1
	first, last := infoWindow(len(ins.lines), room, ins.offset)
	step := last - first
	if key == tea.KeyPgUp {
		step = -step
	}
	ins.offset, _ = infoWindow(len(ins.lines), room, first+step)
}
