package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

func (m *model) deviceList(width, height int) []string {
	var lines []string
	selected := 0
	for i, d := range m.devices {
		if i > 0 && height >= 3*len(m.devices)+1 {
			lines = append(lines, "")
		}
		name, driver := clean(d.DisplayName()), strings.ToUpper(clean(string(d.Driver)))
		if i == m.cursor {
			selected = len(lines)
			lines = append(lines, m.paint(styleSelected, pair("▸ "+name, driver, width)))
		} else {
			lines = append(lines, pair("  "+name, m.paint(styleMuted, driver), width))
		}
		if d.Device != d.DisplayName() {
			lines = append(lines, "  "+m.paint(styleMuted, clean(d.Device)))
		}
		target := m.previewTarget(d, 0)
		lines = append(lines, m.activeProfileLines(target, width)...)
	}
	var heading []string
	if height >= 2 {
		heading = append(heading, m.heading(fmt.Sprintf("Available devices  ·  %d", len(m.devices)), width))
		if height >= 6 {
			heading = append(heading, "")
		}
	}
	room := max(1, height-len(heading))
	start := max(0, min(selected, len(lines)-room))
	return append(heading, lines[start:min(start+room, len(lines))]...)
}

func (m *model) slotPane(width, height int) []string {
	d := m.target.Device
	rows := []string{m.paint(styleTitle, "Choose QMI slot"), clean(d.DisplayName())}
	if d.Device != d.DisplayName() {
		rows = append(rows, m.paint(styleMuted, clean(d.Device)))
	}
	choices := make([]string, len(m.slots))
	for i, slot := range m.slots {
		choices[i] = strconv.Itoa(slot)
	}
	if height >= 8 {
		rows = append(rows, "")
	}
	rows = append(rows, m.paint(styleAccent, "Slot  ·  "+strings.Join(choices, ", ")), m.inputLine(m.input, width))
	if len(rows) > height {
		rows = rows[len(rows)-height:]
	}
	if slot, ok := m.inputSlot(); ok {
		rows = append(rows, m.activeProfileLines(m.previewTarget(d, slot), width)...)
	}
	return rows
}

func (m *model) activeProfileLines(target app.Target, width int) []string {
	prefix := ""
	if target.Slot > 0 {
		prefix = fmt.Sprintf("Slot %d · ", target.Slot)
	}
	preview, ok := m.devicePreviews[target]
	switch {
	case !ok:
		return []string{"  " + m.paint(styleMuted, prefix+"Reading active profiles…")}
	case preview.err != nil && len(preview.profiles) == 0:
		return []string{"  " + m.paint(styleWarn, prefix+"Active profile unavailable: "+clean(preview.err.Error()))}
	case len(preview.profiles) == 0:
		return []string{"  " + m.paint(styleMuted, prefix+"No active profile")}
	}
	var rows []string
	for _, p := range preview.profiles {
		for i, line := range strings.Split(ansi.Wrap(clean(p.Summary()), max(1, width-4), ""), "\n") {
			marker := "  "
			if i == 0 {
				marker = m.paint(styleGood, "● ")
			}
			rows = append(rows, "  "+marker+line)
		}
	}
	if preview.err != nil {
		rows = append(rows, "  "+m.paint(styleWarn, clean(preview.err.Error())))
	}
	return rows
}

func (m *model) devicePane(w, h int) []string {
	switch m.screen {
	case driverScreen:
		return []string{m.paint(styleTitle, "Choose connection type"), "", m.paint(styleAccent, "1") + "   PC/SC reader", m.paint(styleAccent, "2") + "   QMI modem"}
	case pathScreen:
		if h == 1 {
			return []string{m.inputLine(m.input, w)}
		}
		label := "PC/SC reader name"
		if m.target.Driver == app.DriverQMI {
			label = "QMI control port path"
		}
		return []string{m.paint(styleTitle, label), m.inputLine(m.input, w)}
	case portScreen:
		rows := []string{m.paint(styleTitle, "Select eSIM mode and port")}
		rows = append(rows, m.wrapText(styleMuted, "SEP, A1 <target port>, A2, or B <command port>", w)...)
		rows = append(rows, m.inputLine(m.input, w))
		return rows[max(0, len(rows)-h):]
	case slotScreen:
		return m.slotPane(w, h)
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
