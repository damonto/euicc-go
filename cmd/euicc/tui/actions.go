package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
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
			rows := m.visible()
			if len(rows) > 0 {
				options = append(options, action{tea.KeyEnter, "View selected profile", func() tea.Cmd {
					return m.readProfile(rows[m.cursor].ICCID)
				}})
			}
			options = append(options,
				action{'/', "Filter profiles", func() tea.Cmd {
					m.screen, m.input = filterScreen, m.filter
					return nil
				}},
				action{'a', "Download using activation code", func() tea.Cmd { return m.startInstall(downloadOperation, activationPage) }},
				action{'g', "Download using the configured SM-DP+", func() tea.Cmd { return m.startInstall(downloadOperation, identityPage) }},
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
		switch m.detail.State {
		case sgp22.ProfileEnabled:
			options = append(options, m.confirmAction('d', "Disable profile…", disableAction))
		case sgp22.ProfileDisabled:
			options = append(options, m.confirmAction('e', "Enable profile…", enableAction), m.confirmAction('x', "Delete profile…", deleteAction))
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

func (m *model) confirmAction(key rune, label string, operation profileAction) action {
	return action{key, label, func() tea.Cmd {
		m.action, m.screen, m.notice = operation, confirmScreen, ""
		m.deleteConfirmed = false
		return nil
	}}
}

func (m *model) refreshSelected() tea.Cmd {
	if rows := m.visible(); len(rows) > 0 {
		m.detail = rows[m.cursor]
	}
	return m.open(m.target.Slot)
}

func (m *model) actionsKey(key rune) tea.Cmd {
	options := m.actions()
	switch key {
	case tea.KeyUp:
		m.actionCursor = max(0, m.actionCursor-1)
	case tea.KeyDown:
		m.actionCursor = min(len(options)-1, m.actionCursor+1)
	case tea.KeyEsc, tea.KeySpace:
		m.actionsOpen = false
	default:
		if key == tea.KeyEnter && m.actionCursor >= 0 && m.actionCursor < len(options) {
			key = options[m.actionCursor].key
		}
		for _, option := range options {
			if key != option.key {
				continue
			}
			m.actionsOpen = false
			return option.run()
		}
	}
	return nil
}

func (m *model) actionsPane(w, h int) []string {
	opts := m.actions()
	first, last := window(len(opts), m.actionCursor, h)
	var rows []string
	for i := first; i < last; i++ {
		item := opts[i]
		line := fit(tea.KeyPressMsg{Code: item.key}.String(), 5) + "  " + item.label
		if i == m.actionCursor {
			line = m.paint(styleSelected, fit("▸ "+line, w))
		} else {
			line = "  " + line
		}
		rows = append(rows, line)
	}
	return rows
}
