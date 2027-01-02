package tui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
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
		lines = append(lines, "", m.paint(styleAccent, "New nickname"), m.inputLine(m.input, width))
		if len(lines) > height {
			lines = lines[len(lines)-height:]
		}
	case confirmScreen:
		lines = m.scrollPane(m.profileConfirmation(width, height), height, m.confirmOffset)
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

func iccidTail(id string) string {
	if len(id) <= 4 {
		return clean(id)
	}
	return "…" + clean(id[len(id)-4:])
}

func profileState(state sgp22.ProfileState) (icon, label string) {
	switch state {
	case sgp22.ProfileEnabled:
		return "●", "Enabled"
	case sgp22.ProfileDisabled:
		return "○", "Disabled"
	default:
		return "·", "Unknown"
	}
}

func (m *model) stateLabel(state sgp22.ProfileState) string {
	role := styleMuted
	if state == sgp22.ProfileEnabled {
		role = styleGood
	}
	icon, label := profileState(state)
	return m.paint(role, icon+" "+label)
}

type browserLayout struct {
	list, inspector, height int
}

func (m *model) browserLayout(width, height int) browserLayout {
	if m.screen == filterScreen || m.filter != "" {
		height--
	}
	layout := browserLayout{list: width, height: height}
	if m.screen == profilesScreen && width >= 68 && height >= 5 {
		layout.list = min(50, width*2/5-1)
		layout.inspector = width - layout.list - dividerWidth
	}
	return layout
}

func (m *model) profileBrowser(width, height int) []string {
	rows, cursor := m.visible(), m.cursor
	var lines []string
	switch {
	case m.screen == filterScreen:
		rows, cursor = m.matchingProfiles(m.input), 0
		lines = append(lines, m.inputLine(m.input, width))
	case m.filter != "":
		lines = append(lines, pair(m.paint(styleAccent, "/ ")+clean(m.filter), m.paint(styleMuted, "Esc Clear"), width))
	}
	layout := m.browserLayout(width, height)
	if layout.height <= 0 || m.stale || m.busy == openingCard {
		return lines
	}
	if len(rows) == 0 {
		if len(m.profiles) > 0 {
			return append(lines, m.paint(styleMuted, "No matching profiles."))
		}
		lines = append(lines, m.paint(styleTitle, "No profiles installed."))
		if m.screen != filterScreen {
			lines = append(lines, "", m.paint(styleAccent, "a")+"  Download with activation code", m.paint(styleAccent, "g")+"  Use default SM-DP+")
		}
		return lines
	}

	cursor = min(max(0, cursor), len(rows)-1)
	list := m.profileList(rows, cursor, layout.list, layout.height)
	if layout.inspector == 0 {
		return append(lines, list...)
	}

	preview := m.inspectorPane(rows[cursor], layout.inspector, layout.height)
	return append(lines, m.columns(list, preview, layout.list, layout.height)...)
}

func (m *model) profileList(rows []app.Profile, cursor, width, height int) []string {
	var lines []string
	if height >= 3 {
		enabled, unknown := 0, false
		for _, p := range m.profiles {
			if p.State == sgp22.ProfileEnabled {
				enabled++
			} else if p.State != sgp22.ProfileDisabled {
				unknown = true
			}
		}
		title := m.paint(styleTitle, "Installed") + " " + m.paint(styleMuted, fmt.Sprint(len(m.profiles)))
		if len(rows) != len(m.profiles) {
			title = fmt.Sprintf("%d of %d", len(rows), len(m.profiles))
		}
		count := m.paint(styleMuted, "○ 0 enabled")
		if enabled > 0 {
			count = m.paint(styleGood, fmt.Sprintf("● %d enabled", enabled))
		} else if unknown {
			count = m.paint(styleMuted, "· Unknown")
		}
		if width < 24 {
			count = ""
		}
		lines = append(lines, pair(title, count, width))
		if height >= 7 && len(rows) != height-1 {
			lines = append(lines, "")
		}
	}

	// Spend spare rows on providers first, then on space between entries.
	room := height - len(lines)
	twoLines := width >= 16 && room >= 2*len(rows)
	spaced := twoLines && room >= 3*len(rows)-1
	first, last := window(len(rows), cursor, room)
	for i := first; i < last; i++ {
		if spaced && i > first {
			lines = append(lines, "")
		}
		lines = append(lines, m.profileRow(rows[i], width, i == cursor, twoLines)...)
	}
	return lines
}

func (m *model) profileRow(p app.Profile, width int, selected, twoLines bool) []string {
	name, tail := profileName(p), iccidTail(p.ICCID)
	if p.Port != nil {
		name = fmt.Sprintf("P%d · %s", *p.Port, name)
	}
	edge := " "
	primary, secondary, active := stylePlain, styleMuted, styleGood
	if selected {
		edge = "▎"
		if m.theme == nil {
			edge = "▸"
		}
		primary, secondary, active = styleSelected, styleSelectedMuted, styleSelectedGood
	}
	state := secondary
	if p.State == sgp22.ProfileEnabled {
		state = active
	}
	icon, _ := profileState(p.State)
	line := m.paint(primary, edge+" ") + m.paint(state, icon+" ")
	if width < 19 {
		tail = ""
	}
	provider := clean(p.Provider)
	room := width - 4
	end := " " + tail + " "
	if !twoLines && width >= 42 && provider != "" {
		end = " " + fit(provider, min(24, width/3)) + end
	}
	line += m.paint(primary, fit(name, room-ansi.StringWidth(end))) + m.paint(secondary, end)
	if !twoLines {
		return []string{line}
	}
	indent := "    "
	if selected && m.theme != nil {
		indent = "▎   "
	}
	return []string{line, m.paint(primary, indent) + m.paint(secondary, fit(cmp.Or(provider, "—"), room))}
}

func (m *model) profileConfirmation(width, height int) []string {
	margin := min(8, max(0, (width-52)/4))
	width -= 2 * margin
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
	lines := m.wrapText(role, title, width)
	add := func(label string, p app.Profile) {
		if height >= 10 {
			lines = append(lines, "")
		}
		name := m.paint(styleTitle, profileName(p))
		if height < 7 {
			lines = append(lines, pair(name, m.stateLabel(p.State), width))
		} else {
			provider := clip(clean(p.Provider), width/2)
			lines = append(lines, m.heading(label, width), pair(name, m.paint(styleMuted, provider), width))
		}
		lines = append(lines, m.field("ICCID", p.ICCID, width)...)
	}
	label := "Selected profile"
	if m.action == enableAction {
		label = "To enable"
	}
	add(label, m.detail)
	if m.action == enableAction {
		for _, p := range m.profiles {
			if p.State == sgp22.ProfileEnabled && p.ICCID != m.detail.ICCID {
				add("Currently enabled", p)
			}
		}
	}
	for i, s := range lines {
		if s != "" {
			lines[i] = strings.Repeat(" ", margin) + s
		}
	}
	return lines
}
