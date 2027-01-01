package tui

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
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
	if m.actionsOpen {
		return "Actions"
	}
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
		return "Install profile"
	}
	switch m.screen {
	case devicesScreen, driverScreen, pathScreen, slotScreen, portScreen:
		return "Devices"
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

func (m *model) shortcuts() []string {
	if m.install != nil {
		return m.installKeys()
	}
	if m.busy != "" {
		return []string{"q Quit"}
	}
	if m.actionsOpen {
		return []string{"↑↓ Select", "Enter Choose", "Esc Back"}
	}
	switch m.screen {
	case devicesScreen:
		if len(m.devices) == 0 {
			return []string{"Space Actions", "m Manual", "r Refresh", "q Quit"}
		}
		return []string{"Space Actions", "↑↓ Select", "Enter Open", "m Manual", "r Refresh", "q Quit"}
	case driverScreen:
		return []string{"1 PC/SC", "2 QMI", "Esc Back", "q Quit"}
	case pathScreen, slotScreen, portScreen, filterScreen, renameScreen:
		return []string{"Enter Apply", "Ctrl+U Clear", "Esc Cancel"}
	case profilesScreen:
		if m.stale {
			return []string{"Space Actions", "r Reconnect", "d Device", "q Quit"}
		}
		if len(m.visible()) == 0 {
			return []string{"i Card info", "Space Actions", "/ Filter", "r Refresh", "q Quit"}
		}
		return []string{"Enter Details", "i Card info", "Space Actions", "↑↓ Select", "/ Filter", "r Refresh", "q Quit"}
	case detailScreen:
		return []string{"↑↓ Scroll", "PgUp/PgDn Page", "Home/End Jump", "Space Actions", "Esc Profiles"}
	case cardInfoScreen:
		return []string{"↑↓ Scroll", "PgUp/PgDn Page", "Home/End Jump", "r Refresh", "Esc Profiles"}
	case notificationsScreen:
		if len(m.notifications) > 0 {
			return []string{"↑↓ Select", "s Send all", "r Refresh", "Esc Profiles"}
		}
		return []string{"r Refresh", "Esc Profiles"}
	case confirmScreen:
		return []string{"y Confirm", "n/Esc Cancel"}
	default:
		return []string{"r Refresh", "Esc Profiles", "q Quit"}
	}
}

func (m *model) footer(width int) []string {
	var lines []string
	line := ""
	for _, shortcut := range m.shortcuts() {
		key, label, _ := strings.Cut(shortcut, " ")
		chip := m.paint(styleAccent, key) + " " + label
		if line != "" && ansi.StringWidth(line)+2+ansi.StringWidth(chip) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += "  "
		}
		line += chip
	}
	return append(lines, line)
}

func (m *model) frame() (pad, width, room int, header, footer []string) {
	w, h := max(1, m.width), max(1, m.height)
	pad = 0
	if w >= 32 {
		pad = 2
	}
	width = w - pad*2
	brand := m.paint(styleSelected, " eUICC ") + "  " + m.paint(styleTitle, m.section())
	header = []string{brand}
	if m.target.Driver != "" && m.screen >= profilesScreen && h >= 10 {
		header = append(header, m.paint(styleMuted, clip(clean(targetLabel(m.target)), width)))
		if m.eid != "" {
			storage := "Free space unavailable"
			if m.freeStorage != nil {
				storage = "Free space " + app.FormatStorageSize(*m.freeStorage)
			}
			for _, line := range strings.Split(ansi.Wrap("EID "+clean(m.eid)+"   "+storage, width, ""), "\n") {
				header = append(header, m.paint(styleMuted, line))
			}
		}
	}
	if h >= 8 {
		header = append(header, m.paint(styleRule, strings.Repeat("─", width)))
	}
	footer = m.footer(width)
	footer = footer[:min(len(footer), max(1, h/4))]
	if h >= 8 {
		footer = append([]string{m.paint(styleRule, strings.Repeat("─", width))}, footer...)
	}
	if m.install == nil {
		status := m.notice
		role := styleWarn
		if m.busy != "" {
			status = string(m.busy)
			role = styleAccent
		}
		if m.quitting {
			status = "Finishing current operation…"
			role = styleMuted
		}
		if status != "" {
			msg := strings.Split(ansi.Wrap(clean(status), max(1, width-2), ""), "\n")
			for i := range msg {
				msg[i] = m.paint(role, "│ "+msg[i])
			}
			footer = append(msg[:min(len(msg), max(1, min(3, h/6)))], footer...)
		}
	}
	room = max(1, h-len(header)-len(footer))
	return
}

func (m *model) View() tea.View {
	h := max(1, m.height)
	pad, width, room, header, footer := m.frame()
	var body []string
	switch {
	case m.actionsOpen:
		body = m.actionsPane(width, room)
	case m.install != nil:
		body = m.installPane(width, room)
	case m.screen <= portScreen:
		body = m.devicePane(width, room)
	case m.screen == cardInfoScreen || m.screen == notificationsScreen:
		body = m.cardPane(width, room)
	default:
		body = m.profilePane(width, room)
	}
	lines := append(header, body[:min(room, len(body))]...)
	for len(lines) < h-len(footer) {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	lines = lines[:min(len(lines), h)]
	for i, line := range lines {
		if line != "" {
			lines[i] = strings.Repeat(" ", pad) + clip(line, width)
		}
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}

func (m *model) devicePane(w, h int) []string {
	switch m.screen {
	case driverScreen:
		return []string{m.paint(styleTitle, "Choose connection type"), "", m.paint(styleAccent, "1") + "   PC/SC reader", m.paint(styleAccent, "2") + "   QMI modem"}
	case pathScreen:
		label := "PC/SC reader name"
		if m.target.Driver == app.DriverQMI {
			label = "QMI control port path"
		}
		return []string{m.paint(styleTitle, label), m.inputLine(m.input, w)}
	case portScreen:
		return []string{m.paint(styleTitle, "Select eSIM mode and port"), "SEP, A1 <target port>, A2, or B <command port>", m.inputLine(m.input, w)}
	case slotScreen:
		return m.slotPane(w)
	}
	if m.busy == discoveringDevices {
		return nil
	}
	if len(m.devices) == 0 {
		if w >= 55 && h >= 6 {
			return []string{"", m.paint(styleRule, "   ╭─────╮") + "     " + m.paint(styleTitle, "No devices found"),
				m.paint(styleRule, "   │ ▦   ╰╮") + "    Connect a PC/SC reader or a QMI modem.",
				m.paint(styleRule, "   │      │"), m.paint(styleRule, "   ╰──────╯") + "    " + m.paint(styleAccent, "m") + "  Enter a device manually"}
		}
		lines := []string{m.paint(styleTitle, "No devices found")}
		lines = append(lines, strings.Split(ansi.Wrap("Connect a PC/SC reader or a QMI modem.", w, ""), "\n")...)
		return append(lines, m.paint(styleAccent, "m")+"  Manual connection")
	}
	return m.deviceList(w, h)
}

func (m *model) cardPane(w, h int) []string {
	if m.busy != "" {
		return nil
	}
	if m.screen == cardInfoScreen {
		return m.infoPane(w, h)
	}
	if len(m.notifications) == 0 {
		if m.notice != "" {
			return nil
		}
		return []string{m.paint(styleGood, "No pending notifications.")}
	}
	n := m.notifications[m.notificationCursor]
	details := m.field("Recipient", n.Address, w)
	if n.ICCID != "" {
		details = append(details, m.field("ICCID", n.ICCID, w)...)
	}
	rows := []string{m.paint(styleTitle, fmt.Sprintf("Pending delivery  ·  %d", len(m.notifications)))}
	first, last := window(len(m.notifications), m.notificationCursor, max(1, h-len(details)-2))
	for i := first; i < last; i++ {
		item := m.notifications[i]
		row := fmt.Sprintf("%4d  %s  %s", item.Sequence, fit(clean(item.Operation), 9), clean(item.Address))
		if i == m.notificationCursor {
			row = m.paint(styleSelected, fit("▸ "+row, w))
		} else {
			row = "  " + row
		}
		rows = append(rows, row)
	}
	return append(append(rows, ""), details...)
}
