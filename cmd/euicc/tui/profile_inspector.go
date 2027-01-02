package tui

import (
	"cmp"
	"fmt"
	"strconv"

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
	request  previewRequest
	result   inspectorReply
	selected string
	offset   int
}

func (ins *profileInspector) reset() {
	ins.request.stop()
	*ins = profileInspector{request: ins.request}
}

func (ins *profileInspector) receive(r inspectorReply) {
	if ins.request.finish(r.epoch) {
		ins.result = r
	}
}

func (m *model) syncInspector() tea.Cmd {
	if m.screen != profilesScreen || m.busy != "" || m.install != nil || m.stale || m.quitting || m.actionsOpen {
		return nil
	}
	p, ok := m.selectedProfile()
	if !ok || p.ICCID == "" {
		return nil
	}
	selected := p.ICCID
	ins := &m.inspector
	if ins.selected != selected {
		ins.selected = selected
		ins.offset = 0
	}
	if ins.request.pending() || ins.result.id == selected {
		return nil
	}
	frame := m.frame()
	if m.browserLayout(frame.width, frame.height).inspector == 0 {
		return nil
	}
	ctx, epoch := ins.request.start(m.ctx)
	conn := m.conn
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
	title, lines := m.inspectorRows(selected, width, height)
	room := height - 1
	first, last := infoWindow(len(lines), room, m.inspector.offset)
	page := append([]string{title}, lines[first:last]...)
	if len(lines) > room {
		page = append(page, m.paint(styleMuted, fmt.Sprintf("PgUp/PgDn  %d–%d / %d", first+1, last, len(lines))))
	}
	return page
}

func (m *model) inspectorRows(selected app.Profile, width, height int) (string, []string) {
	p := selected
	status := "Reading details…"
	if r := m.inspector.result; r.id != "" && r.id == selected.ICCID {
		if r.err == nil {
			p = r.profile
			status = ""
		} else {
			status = "Details unavailable: " + clean(r.err.Error())
		}
	}
	title := pair(m.paint(styleTitle, profileName(p)), m.stateLabel(p.State), width)
	var lines []string
	group := func(title string) {
		if height >= 14 {
			lines = append(lines, "")
		}
		lines = append(lines, m.heading(title, width))
	}
	field := func(label, value string) {
		if value != "" {
			lines = append(lines, m.field(label, value, width)...)
		}
	}
	if height >= 8 {
		group("Identity")
	}
	field("ICCID", p.ICCID)
	if status != "" {
		lines = append(lines, m.paint(styleMuted, clip(status, width)))
	}
	field("Name", p.Name)
	field("Class", p.Class)
	if p.Port != nil {
		field("eSIM port", strconv.Itoa(int(*p.Port)))
	}
	meta := p.Metadata
	if p.Provider != "" || meta != nil && meta.Owner != nil {
		group("Network")
		field("Provider", p.Provider)
		if meta != nil && meta.Owner != nil {
			field("MCC", meta.Owner.MCC)
			field("MNC", meta.Owner.MNC)
		}
	}
	if meta != nil && meta.PolicyRules != nil {
		group("Policy")
		value := cmp.Or(meta.PolicyRules.Summary(), "No restrictions")
		lines = append(lines, m.wrapText(styleMuted, value, width)...)
	}
	return title, lines
}

func (m *model) pageInspector(key rune) {
	p, ok := m.selectedProfile()
	if !ok {
		return
	}
	frame := m.frame()
	layout := m.browserLayout(frame.width, frame.height)
	if layout.inspector == 0 {
		return
	}
	_, lines := m.inspectorRows(p, layout.inspector, layout.height)
	m.inspector.offset = scrollOffset(key, len(lines), layout.height-1, m.inspector.offset)
}
