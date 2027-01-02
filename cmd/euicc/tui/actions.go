package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

var errUseV3 = fmt.Errorf("restart with euicc --rsp-version v3 (%w)", lpa.ErrV3Required)

type profileAction uint8

const (
	enableAction profileAction = iota + 1
	disableAction
	deleteAction
	renameAction
)

type action struct {
	key   rune
	label string
	run   func() tea.Cmd
}

func (m *model) actions() []action {
	var options []action
	switch m.screen {
	case devicesScreen:
		if len(m.devices) > 0 {
			options = append(options, action{tea.KeyEnter, "Open selected device", func() tea.Cmd { return m.choose(m.devices[m.cursor]) }})
		}
		return append(options,
			action{'m', "Connect manually", func() tea.Cmd {
				m.screen, m.notice = driverScreen, ""
				return nil
			}},
			action{'r', "Scan for devices", m.discover},
		)
	case profilesScreen:
		if !m.stale {
			if p, ok := m.selectedProfile(); ok {
				options = append(options, action{tea.KeyEnter, "View selected profile", func() tea.Cmd {
					return m.readProfile(p.ICCID)
				}})
				options = m.appendProfileActions(options, p)
			}
			options = append(options,
				action{'/', "Filter profiles", func() tea.Cmd {
					m.screen, m.input = filterScreen, m.filter
					return nil
				}},
				action{'a', "Download with activation code", func() tea.Cmd { return m.startInstall(downloadOperation, activationPage) }},
				action{'g', "Use default SM-DP+", func() tea.Cmd { return m.startInstall(downloadOperation, identityPage) }},
				m.v3Action('t', "Transfer or resume by ICCID", func() tea.Cmd { return m.startInstall(transferOperation, transferByICCIDPage) }),
				m.v3Action('v', "Recover a profile after device change", func() tea.Cmd { return m.startInstall(recoveryOperation, recoveryPage) }),
				m.v3Action('u', "Run remote profile management…", func() tea.Cmd { return m.startInstall(rpmOperation, activationPage) }),
				action{'s', "Discover profiles via SM-DS", func() tea.Cmd { return m.startInstall(discoveryOperation, serverPage) }},
				action{'n', "Pending notifications", m.showNotifications},
				action{'i', "Card information", m.showCardInfo},
			)
		}
		if m.target.Driver == app.DriverCCID {
			options = append(options, action{'p', "Select eSIM port…", func() tea.Cmd {
				m.screen, m.input, m.notice = portScreen, "", ""
				return nil
			}})
		}
		return append(options,
			action{'r', "Refresh card", m.refreshSelected},
			action{'d', "Switch device", m.discover},
		)
	case detailScreen:
		options = append(options, action{'n', "Rename profile", func() tea.Cmd {
			m.screen, m.input = renameScreen, m.detail.Nickname
			return nil
		}})
		options = append(options, action{'r', "Jump to raw data", func() tea.Cmd {
			m.infoOffset = m.infoPage(m.frame().width).raw
			return nil
		}})
		if m.detail.RPMPollingAddress != "" {
			options = append(options, m.v3Action('u', "Check profile for remote updates…", func() tea.Cmd {
				m.startInstall(pollOperation, identityPage)
				m.install.iccid, m.install.host = m.detail.ICCID, m.detail.RPMPollingAddress
				return nil
			}))
		}
		if m.detail.TransferSupported {
			options = append(options, m.v3Action('t', "Transfer profile to a new device…", func() tea.Cmd {
				m.startInstall(transferOperation, destinationEIDPage)
				m.install.iccid = m.detail.ICCID
				return nil
			}))
		}
		options = m.appendProfileActions(options, m.detail)
	}
	return options
}

func (m *model) appendProfileActions(options []action, p app.Profile) []action {
	switch p.State {
	case sgp22.ProfileEnabled:
		disableKey := 'd'
		if m.screen == profilesScreen {
			disableKey = 'D' // Lowercase d switches devices in the list.
		}
		options = append(options, m.confirmAction(disableKey, "Disable profile…", disableAction, p))
	case sgp22.ProfileDisabled:
		options = append(options, m.confirmAction('e', "Enable profile…", enableAction, p))
		if m.screen == detailScreen {
			options = append(options, m.confirmAction('x', "Delete profile…", deleteAction, p))
		}
	}
	return options
}

func (m *model) v3Action(key rune, label string, run func() tea.Cmd) action {
	if m.version != lpa.V3 {
		run = func() tea.Cmd {
			m.notice = errUseV3.Error()
			return nil
		}
	}
	return action{key, label, run}
}

func (m *model) confirmAction(key rune, label string, operation profileAction, p app.Profile) action {
	return action{key, label, func() tea.Cmd {
		m.confirmFrom, m.confirmOffset = m.screen, 0
		m.detail = p
		m.action, m.screen, m.notice = operation, confirmScreen, ""
		m.deleteConfirmed = false
		return nil
	}}
}

func (m *model) refreshSelected() tea.Cmd {
	if p, ok := m.selectedProfile(); ok {
		m.detail = p
	}
	return m.open(m.target.Slot)
}

// The menu and direct shortcuts use the same actions for the current selection.
func (m *model) actionsKey(key rune) tea.Cmd {
	options := m.actions()
	if key == tea.KeySpace {
		m.actionsOpen = !m.actionsOpen && len(options) > 0
		m.actionCursor = 0
		return nil
	}
	if m.actionsOpen {
		switch key {
		case tea.KeyUp, tea.KeyDown:
			m.actionCursor = moveCursor(key, m.actionCursor, len(options))
			return nil
		case tea.KeyEsc:
			m.actionsOpen = false
			return nil
		case tea.KeyEnter:
			if m.actionCursor >= len(options) {
				return nil
			}
			m.actionsOpen = false
			return options[m.actionCursor].run()
		}
	}
	for _, option := range options {
		if key == option.key {
			m.actionsOpen = false
			return option.run()
		}
	}
	return nil
}

func (m *model) actionSubject() string {
	p := m.detail
	switch m.screen {
	case devicesScreen:
		if len(m.devices) == 0 {
			return "Devices"
		}
		return clean(m.devices[m.cursor].DisplayName())
	case profilesScreen:
		var ok bool
		p, ok = m.selectedProfile()
		if !ok {
			return "Profiles"
		}
	}
	return profileName(p) + " · " + iccidTail(p.ICCID)
}

func (m *model) actionsPane(w, h int) []string {
	opts := m.actions()
	framed := w >= 24 && h >= 6
	var rows []string
	if framed {
		w -= 4
		h -= 2
		hint := "Esc"
		if len(opts) > h-2 {
			hint = fmt.Sprintf("%d/%d", m.actionCursor+1, len(opts))
		}
		rows = append(rows, pair(m.paint(styleTitle, "Quick actions"), m.paint(styleMuted, hint), w))
		if h >= 5 {
			rows = append(rows, m.heading(m.actionSubject(), w))
		}
	}
	room := h - len(rows)
	spaced := room >= 2*len(opts)
	grouped := m.screen == profilesScreen && room >= len(opts)+2
	first, last := window(len(opts), m.actionCursor, room)
	for i := first; i < last; i++ {
		item := opts[i]
		key := string(item.key)
		if item.key == tea.KeyEnter {
			key = "Enter"
		}
		if spaced || grouped && i > 0 && (item.key == 'a' || item.key == 'n') {
			rows = append(rows, "")
		}
		label := item.label
		if i == m.actionCursor {
			rows = append(rows, m.paint(styleSelected, fit(pair("▸ "+label, key, w), w)))
		} else {
			if item.key == 'x' {
				label = m.paint(styleDanger, label)
			}
			rows = append(rows, pair("  "+label, m.paint(styleAccent, key), w))
		}
	}
	if !framed {
		return rows
	}
	border := strings.Repeat("─", w+2)
	box := []string{m.paint(styleAccent, "╭"+border+"╮")}
	for _, line := range rows {
		box = append(box, m.paint(styleAccent, "│ ")+fit(line, w)+m.paint(styleAccent, " │"))
	}
	return append(box, m.paint(styleAccent, "╰"+border+"╯"))
}

func (m *model) overlayActions(lines []string, width int) {
	w := min(width, 50)
	box := m.actionsPane(w, max(1, len(lines)-4))
	x, y := (width-w)/2, (len(lines)-len(box))/2
	for i, line := range lines {
		base := ansi.Strip(line)
		if i < y || i >= y+len(box) {
			// Leave the menu shortcuts at the bottom at full contrast.
			if i < len(lines)-2 {
				lines[i] = m.paint(styleBackdrop, base)
			}
			continue
		}
		left := fit(ansi.Cut(base, 0, max(0, x-1)), x)
		right := ""
		if x+w < width {
			right = " " + ansi.Cut(base, x+w+1, width)
		}
		lines[i] = m.paint(styleBackdrop, left) + fit(box[i-y], w) + m.paint(styleBackdrop, right)
	}
}
