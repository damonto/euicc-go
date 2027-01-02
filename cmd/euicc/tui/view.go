package tui

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
)

func clean(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}

func shorten(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:4] + "…" + id[len(id)-4:]
}

func (m *model) section() string {
	if m.install != nil {
		switch m.install.operation {
		case transferOperation:
			return "Device change"
		case recoveryOperation:
			return "Profile recovery"
		case rpmOperation, pollOperation:
			return "Remote profile management"
		case discoveryOperation, eventOperation:
			return "SM-DS discovery"
		}
		return "Download"
	}
	if m.screen.selectingDevice() {
		return "Devices"
	}
	switch m.screen {
	case portScreen:
		return "eSIM port"
	case cardInfoScreen:
		return "Card information"
	case notificationsScreen:
		return "Notifications"
	case detailScreen:
		return "Profile details"
	case confirmScreen:
		return "Confirm change"
	case renameScreen:
		return "Rename profile"
	case filterScreen:
		return "Filter profiles"
	default:
		return "Profiles"
	}
}

func (s screen) selectingDevice() bool {
	switch s {
	case devicesScreen, driverScreen, pathScreen, slotScreen:
		return true
	}
	return false
}

// frameLayout describes the body and the rows reserved around it. Measuring the
// viewport for a keypress doesn't render any styles, shortcuts or borders.
type frameLayout struct {
	pad, width, height             int
	bars, rules, topGap, bottomGap bool
	card                           cardHeader
	status                         []string
	statusStyle                    textStyle
}

type cardHeader struct {
	width        int
	logo         []string
	eid, storage string
	wrapped      []string
}

func (c cardHeader) height() int {
	rows := 1 + len(c.wrapped) // title and any wrapped EID
	if c.storage != "" {
		rows++ // Storage either shares the EID row or sits below it.
	}
	return max(rows, len(c.logo))
}

func (m *model) cardHeader(width, height int) cardHeader {
	if m.target.Driver == "" || m.screen.selectingDevice() {
		return cardHeader{}
	}
	c := cardHeader{width: width}
	if m.eid == "" || height < 10 {
		return c
	}
	if width >= 68 && height >= 20 {
		c.logo = []string{"╭──╮ ", "│▦ ╰╮", "╰───╯"}
		c.width -= ansi.StringWidth(c.logo[0]) + 2
	}
	c.eid = clean(m.eid)
	c.storage = "Free space unavailable"
	if m.freeStorage != nil {
		c.storage = "Free space " + app.FormatStorageSize(*m.freeStorage)
	}
	if ansi.StringWidth("EID "+c.eid)+3+ansi.StringWidth(c.storage) <= c.width {
		return c
	}
	// Never truncate an EID or split a storage size from its unit.
	c.wrapped = strings.Split(ansi.Hardwrap("EID "+c.eid, c.width, true), "\n")
	c.eid = ""
	if len(c.wrapped) > height/3 {
		c.wrapped, c.storage = nil, ""
	} else if ansi.StringWidth(c.storage) > c.width {
		c.storage = ""
	}
	return c
}

func (m *model) statusMessage() (string, textStyle) {
	switch {
	case m.install != nil:
		return "", stylePlain
	case m.quitting:
		return "Finishing current operation…", styleMuted
	case m.busy != "":
		return string(m.busy), styleAccent
	default:
		return m.notice, styleWarn
	}
}

func (m *model) frame() frameLayout {
	w, h := max(1, m.width), max(1, m.height)
	f := frameLayout{height: h, bars: h >= 3, rules: h >= 9, topGap: h >= 18, bottomGap: h >= 24}
	switch {
	case w >= 48:
		f.pad = 2
	case w >= 32:
		f.pad = 1
	}
	f.width = w - f.pad*2
	if f.bars {
		f.card = m.cardHeader(f.width, h)
		f.height -= f.card.height() + 1 // header and shortcuts
	}
	if f.rules {
		f.height -= 2
	}
	if f.topGap {
		f.height--
	}
	if f.bottomGap {
		f.height--
	}
	if status, role := m.statusMessage(); status != "" {
		lines := strings.Split(ansi.Wrap(clean(status), max(1, f.width-2), ""), "\n")
		f.status = lines[:min(len(lines), max(1, min(3, h/6)))]
		f.statusStyle = role
		f.height -= len(f.status)
	}
	f.height = max(1, f.height)
	return f
}

func (m *model) header(f frameLayout) []string {
	title := m.paint(styleTitle, m.section())
	if f.width >= 26 {
		title = m.paint(styleAccent, "eUICC") + m.paint(styleMuted, "  /  ") + title
	}
	c := f.card
	if c.width == 0 {
		rsp := "RSP v2"
		if m.version == lpa.V3 {
			rsp = "RSP v3"
		}
		return []string{pair(title, m.paint(styleMuted, rsp), f.width)}
	}
	driver := strings.ToUpper(string(m.target.Driver))
	if m.target.Driver == app.DriverQMI {
		driver += fmt.Sprintf(" · Slot %d", m.target.Slot)
	}
	room := c.width - ansi.StringWidth(title) - ansi.StringWidth(driver) - 5
	target := driver
	if room >= 12 {
		target = clip(clean(m.target.Device.Device), room) + " · " + driver
	} else if room < -3 {
		target = ""
	}
	rows := []string{pair(title, m.paint(styleMuted, target), c.width)}
	storage := m.paint(styleMuted, c.storage)
	if c.eid != "" {
		rows = append(rows, pair(m.paint(styleMuted, "EID ")+c.eid, storage, c.width))
	} else {
		rows = append(rows, c.wrapped...)
		if storage != "" {
			rows = append(rows, storage)
		}
	}
	for len(rows) < len(c.logo) {
		rows = append(rows, "")
	}
	for i, part := range c.logo {
		rows[i] = m.paint(styleAccent, part) + "  " + rows[i]
	}
	return rows
}

func (m *model) body(width, height int) []string {
	switch {
	case m.install != nil:
		return m.installPane(width, height)
	case m.screen.selectingDevice() || m.screen == portScreen:
		return m.devicePane(width, height)
	case m.screen == cardInfoScreen || m.screen == notificationsScreen:
		return m.cardPane(width, height)
	default:
		return m.profilePane(width, height)
	}
}

func (m *model) View() tea.View {
	f := m.frame()
	h := max(1, m.height)
	lines := make([]string, 0, h)
	if f.bars {
		lines = append(lines, m.header(f)...)
	}
	var rule string
	if f.rules {
		rule = m.rule(f.width)
		lines = append(lines, rule)
	}
	if f.topGap {
		lines = append(lines, "")
	}
	end := len(lines) + f.height
	body := m.body(f.width, f.height)
	lines = append(lines, body[:min(f.height, len(body))]...)
	for len(lines) < end {
		lines = append(lines, "")
	}
	for _, s := range f.status {
		lines = append(lines, m.paint(f.statusStyle, "│ "+s))
	}
	if f.rules {
		lines = append(lines, rule)
	}
	if f.bars {
		lines = append(lines, m.footer(f.width))
	}
	if f.bottomGap {
		lines = append(lines, "")
	}
	lines = lines[:min(len(lines), h)]
	if m.actionsOpen {
		m.overlayActions(lines, f.width)
	}
	padding := strings.Repeat(" ", f.pad)
	for i, line := range lines {
		if line != "" {
			lines[i] = padding + clip(line, f.width)
		}
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}
