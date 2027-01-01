package tui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/sgp22"
)

func (m *model) profilePane(width, height int) []string {
	if width < 1 || height < 1 {
		return nil
	}
	var lines []string
	switch m.screen {
	case profilesScreen, filterScreen:
		lines = m.profileBrowser(width, height)
	case detailScreen:
		return m.infoPane(width, height)
	case renameScreen:
		lines = []string{m.paint(styleTitle, profileName(m.detail))}
		lines = append(lines, m.field("ICCID", m.detail.ICCID, width)...)
		lines = append(lines, "", m.paint(styleAccent, "New nickname"), m.inputLine(clean(m.input), width))
	case confirmScreen:
		lines = m.profileConfirmation(width)
	}
	lines = lines[:min(height, len(lines))]
	for i, line := range lines {
		lines[i] = clip(line, width)
	}
	return lines
}

func profileName(p app.Profile) string {
	return clean(cmp.Or(p.Nickname, p.Name, shorten(p.ICCID), "Unnamed profile"))
}

func profileState(state sgp22.ProfileState) string {
	switch state {
	case sgp22.ProfileEnabled:
		return "● Enabled"
	case sgp22.ProfileDisabled:
		return "○ Disabled"
	default:
		return "· Unknown"
	}
}

func (m *model) stateLabel(state sgp22.ProfileState) string {
	role := styleMuted
	if state == sgp22.ProfileEnabled {
		role = styleGood
	}
	return m.paint(role, profileState(state))
}

func (m *model) profileBrowser(width, height int) []string {
	rows, cursor := m.visible(), m.cursor
	var lines []string
	switch {
	case m.screen == filterScreen:
		rows, cursor = m.matchingProfiles(m.input), 0
		lines = append(lines, m.inputLine(clean(m.input), width))
	case m.filter != "":
		lines = append(lines, m.paint(styleAccent, "Filter  ")+clip(clean(m.filter), max(1, width-8)))
	}

	if m.stale || m.busy == openingCard {
		return lines // The status area reports progress or the reconnect action.
	}
	if len(rows) == 0 {
		message := "No profiles installed."
		if len(m.profiles) > 0 {
			message = "No matching profiles."
		}
		lines = append(lines, m.paint(styleMuted, message))
		return lines[:min(height, len(lines))]
	}

	cursor = min(max(0, cursor), len(rows)-1)
	area := height - len(lines)
	if area <= 0 {
		return lines[:height]
	}
	split := inspectorFits(width, area) && m.screen != filterScreen
	listWidth := width
	if split {
		listWidth = width * 2 / 5
	}

	enabled := 0
	for _, p := range m.profiles {
		if p.State == sgp22.ProfileEnabled {
			enabled++
		}
	}
	summary := fmt.Sprintf("%d installed · %d enabled", len(m.profiles), enabled)
	if len(rows) != len(m.profiles) {
		summary = fmt.Sprintf("%d of %d profiles", len(rows), len(m.profiles))
	}
	list := []string{}
	if area >= 4 {
		list = append(list, m.paint(styleTitle, summary), "")
	}
	if area >= 3 && listWidth >= 22 {
		list = append(list, m.paint(styleMuted, profileColumns(listWidth, "", "PROFILE", "STATE", "PROVIDER", "ICCID", split)))
	}

	first, last := window(len(rows), cursor, area-len(list))
	for i := first; i < last; i++ {
		p := rows[i]
		marker, state := " ", profileState(p.State)
		if i == cursor {
			marker = "▸"
		} else if listWidth >= 22 {
			state = m.stateLabel(p.State)
		}
		name := profileName(p)
		if p.Port != nil {
			name = fmt.Sprintf("P%d · %s", *p.Port, name)
		}
		row := profileColumns(listWidth, marker, name, state, clean(p.Provider), shorten(p.ICCID), split)
		if i == cursor {
			row = m.paint(styleSelected, fit(row, listWidth))
		}
		list = append(list, row)
	}
	if !split {
		return append(lines, list...)
	}

	rightWidth := width - listWidth - 3
	selected := rows[cursor]
	preview := m.inspectorPane(selected, rightWidth, area)
	for i := 0; i < min(area, max(len(list), len(preview))); i++ {
		var left, right string
		if i < len(list) {
			left = list[i]
		}
		if i < len(preview) {
			right = preview[i]
		}
		lines = append(lines, fit(left, listWidth)+m.paint(styleRule, " │ ")+clip(right, rightWidth))
	}
	return lines
}

// Narrow lists give their space to the profile name and state. In a split
// layout the adjacent preview already identifies the card profile in full.
func profileColumns(width int, marker, name, state, provider, id string, split bool) string {
	if width < 22 {
		return clip(fmt.Sprintf("%1s %s %s", marker, strings.SplitN(state, " ", 2)[0], name), width)
	}
	hasID := !split && width >= 42
	hasProvider := width >= 64 || (split && width >= 48)
	nameWidth := width - 2 - 2 - 10
	if hasID {
		nameWidth -= 12
	}
	var providerWidth int
	if hasProvider {
		providerWidth = min(24, nameWidth/3)
		nameWidth -= providerWidth + 2
	}
	row := fmt.Sprintf("%1s %s  %s", marker, fit(name, nameWidth), fit(state, 10))
	if hasProvider {
		row += "  " + fit(provider, providerWidth)
	}
	if hasID {
		row += "  " + id
	}
	return clip(row, width)
}

func (m *model) profileConfirmation(width int) []string {
	title, role := "Enable this profile?", styleAccent
	switch m.action {
	case deleteAction:
		title, role = "Permanently delete this profile?", styleDanger
		if m.deleteConfirmed {
			title = "Confirm permanent removal from this card?"
		}
	case disableAction:
		title, role = "Disable this profile?", styleWarn
	}
	lines := []string{m.paint(role, title), m.paint(styleTitle, profileName(m.detail))}
	lines = append(lines, m.field("ICCID", m.detail.ICCID, width)...)
	if m.action == enableAction {
		for _, p := range m.profiles {
			if p.State == sgp22.ProfileEnabled && p.ICCID != m.detail.ICCID {
				lines = append(lines, m.paint(styleMuted, "Currently enabled")+"  "+profileName(p))
				lines = append(lines, m.field("ICCID", p.ICCID, width)...)
			}
		}
	}
	return lines
}
