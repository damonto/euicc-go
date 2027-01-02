package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/driver/iso7816"
)

type shortcut struct {
	key, label string
}

func (s shortcut) width() int {
	return ansi.StringWidth(s.key) + 1 + ansi.StringWidth(s.label)
}

func (m *model) shortcuts(width int) []shortcut {
	if m.install != nil {
		return m.installKeys(width)
	}
	if m.busy != "" {
		return []shortcut{{"q", "Quit"}}
	}
	if m.actionsOpen {
		return []shortcut{{"↑↓", "Select"}, {"Enter", "Choose"}, {"Esc", "Back"}}
	}
	switch m.screen {
	case devicesScreen:
		if len(m.devices) == 0 {
			return []shortcut{{"Space", "Actions"}, {"m", "Manual"}, {"r", "Refresh"}, {"q", "Quit"}}
		}
		return []shortcut{{"Enter", "Open"}, {"Space", "Actions"}, {"m", "Manual"}, {"r", "Refresh"}, {"q", "Quit"}}
	case driverScreen:
		return []shortcut{{"1", "PC/SC"}, {"2", "QMI"}, {"Esc", "Back"}, {"q", "Quit"}}
	case pathScreen, slotScreen, portScreen, filterScreen, renameScreen:
		return []shortcut{{"Enter", "Apply"}, {"Ctrl+U", "Clear"}, {"Esc", "Cancel"}}
	case profilesScreen:
		if m.stale {
			return []shortcut{{"r", "Reconnect"}, {"d", "Device"}, {"Space", "Actions"}, {"q", "Quit"}}
		}

		if width < 25 {
			return []shortcut{{"a", "Download"}, {"Space", "Menu"}}
		}
		keys := make([]shortcut, 0, 7)
		if width >= 76 {
			keys = append(keys, shortcut{"↑↓", "Move"})
		}
		if len(m.visible()) > 0 && width >= 37 {
			view := "Details"
			if width < 40 {
				view = "View"
			}
			keys = append(keys, shortcut{"Enter", view})
		}
		filter := shortcut{"/", "Filter"}
		if m.filter != "" {
			filter = shortcut{"Esc", "Clear"}
		}
		return append(keys, shortcut{"Space", "Actions"}, shortcut{"a", "Download"}, filter, shortcut{"i", "Card"}, shortcut{"q", "Quit"})
	case detailScreen:
		if width < 50 {
			return []shortcut{{"Space", "Actions"}, {"r", "Raw data"}, {"Esc", "Back"}}
		}
		return []shortcut{{"↑↓", "Scroll"}, {"r", "Raw data"}, {"Space", "Actions"}, {"Esc", "Profiles"}}
	case cardInfoScreen:
		return []shortcut{{"↑↓", "Scroll"}, {"PgUp/PgDn", "Page"}, {"Home/End", "Jump"}, {"r", "Refresh"}, {"Esc", "Profiles"}}
	case notificationsScreen:
		if len(m.notifications) > 0 {
			return []shortcut{{"↑↓", "Select"}, {"s", "Send all"}, {"r", "Refresh"}, {"Esc", "Profiles"}}
		}
		return []shortcut{{"r", "Refresh"}, {"Esc", "Profiles"}}
	case confirmScreen:
		return []shortcut{{"y", "Confirm"}, {"n/Esc", "Cancel"}}
	default:
		return []shortcut{{"r", "Refresh"}, {"Esc", "Profiles"}, {"q", "Quit"}}
	}
}

func (m *model) installKeys(width int) []shortcut {
	f := m.install
	if width < 42 && f.editable() {
		switch {
		case f.page == activationPage:
			return []shortcut{{"Enter", "Next"}, {"Tab", "Field"}, {"Esc", "Cancel"}}
		case f.page == identityPage && m.target.MEP == iso7816.SEP:
			return []shortcut{{"Enter", "Next"}, {"F2", "Type"}, {"Esc", "Cancel"}}
		default:
			return []shortcut{{"Enter", "Next"}, {"Ctrl+U", "Clear"}, {"Esc", "Cancel"}}
		}
	}
	switch f.page {
	case identityPage:
		if m.target.MEP == iso7816.SEP {
			return []shortcut{{"Enter", "Continue"}, {"F2", "Form factor"}, {"Ctrl+U", "Clear"}, {"Esc", "Cancel"}}
		}
	case progressPage:
		return []shortcut{{"Esc", "Cancel"}, {"q", "Quit"}}
	case activationPage:
		return []shortcut{{"Enter", "Continue"}, {"Tab", "Next field"}, {"Ctrl+U", "Clear"}, {"Esc", "Cancel"}}
	case consentPage:
		if f.prompt.text == "" {
			return []shortcut{{"y", "Install"}, {"n", "Reject"}, {"Esc", "Postpone"}}
		}
		return []shortcut{{"y", "Confirm"}, {"n", "Reject"}, {"Esc", "Postpone"}}
	case eventsPage:
		if len(f.outcome.Events) == 0 {
			return []shortcut{{"Esc", "Profiles"}}
		}
		return []shortcut{{"↑↓", "Select"}, {"Enter", "Open event"}, {"Esc", "Profiles"}}
	case outcomePage:
		keys := []shortcut{{"Enter", "Profiles"}}
		if f.pendingNotification() != nil {
			keys = append(keys, shortcut{"s", "Retry delivery"})
		}
		return keys
	}
	return []shortcut{{"Enter", "Continue"}, {"Ctrl+U", "Clear"}, {"Esc", "Cancel"}}
}

// A shortcut occupies one indivisible slot. Preserve navigation back out of
// a screen when there isn't room for the full list.
func (m *model) footer(width int) string {
	keys := m.shortcuts(width)
	total := 0
	for _, k := range keys {
		total += k.width()
	}
	for len(keys) > 1 && total+2*(len(keys)-1) > width {
		i := len(keys) - 1
		if keys[i].key == "Esc" || keys[i].key == "n/Esc" {
			i--
		}
		total -= keys[i].width()
		keys = append(keys[:i], keys[i+1:]...)
	}
	var line strings.Builder
	gaps := len(keys) - 1
	spaces := width - total
	for i, k := range keys {
		if i != 0 {
			n := spaces / gaps
			line.WriteString(strings.Repeat(" ", n))
			gaps--
			spaces -= n
		}
		line.WriteString(m.paint(styleAccent, k.key) + " " + m.paint(styleMuted, k.label))
	}
	return clip(line.String(), width)
}
