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
		if i == m.cursor {
			selected = len(lines)
		}
		label := strings.ToUpper(clean(string(d.Driver))) + "  " + clean(d.DisplayName())
		if i == m.cursor {
			lines = append(lines, m.paint(styleSelected, fit("▸ "+label, width)))
		} else {
			lines = append(lines, "  "+clip(label, width-2))
		}
		if d.Device != d.DisplayName() {
			lines = append(lines, "  "+m.paint(styleMuted, clean(d.Device)))
		}
		target := m.previewTarget(d, 0)
		lines = append(lines, m.activeProfileLines(target, width)...)
	}
	room := max(1, height-1)
	start := max(0, min(selected, len(lines)-room))
	body := lines[start:min(start+room, len(lines))]
	if height < 2 {
		return body
	}
	return append([]string{m.paint(styleTitle, fmt.Sprintf("Available devices  ·  %d", len(m.devices)))}, body...)
}

func (m *model) slotPane(width int) []string {
	d := m.target.Device
	rows := []string{m.paint(styleTitle, "Choose QMI slot"), clean(d.DisplayName())}
	if d.Device != d.DisplayName() {
		rows = append(rows, clean(d.Device))
	}
	choices := make([]string, len(m.slots))
	for i, slot := range m.slots {
		choices[i] = strconv.Itoa(slot)
	}
	rows = append(rows, m.paint(styleMuted, "Slot  ·  "+strings.Join(choices, ", ")), m.inputLine(m.input, width))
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
		for _, line := range strings.Split(ansi.Wrap("Active · "+clean(p.Summary()), max(1, width-2), ""), "\n") {
			rows = append(rows, "  "+line)
		}
	}
	if preview.err != nil {
		rows = append(rows, "  "+m.paint(styleWarn, clean(preview.err.Error())))
	}
	return rows
}
