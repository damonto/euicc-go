package tui

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

func TestActionsMenuUsesCurrentProfile(t *testing.T) {
	m, c := setup(t)
	drain(m, press(m, tea.KeyDown))
	drain(m, press(m, tea.KeyEnter))
	drain(m, press(m, tea.KeySpace))
	if !m.actionsOpen || !strings.Contains(m.View().Content, "Delete profile") {
		t.Fatal(m.View().Content)
	}
	drain(m, typeText(m, "x"))
	if m.actionsOpen || m.screen != confirmScreen || c.writes != 0 || m.detail.Name != "Travel" {
		t.Fatal("menu action must confirm the selected target")
	}
	drain(m, press(m, tea.KeyEsc))
	drain(m, press(m, tea.KeySpace))
	drain(m, press(m, tea.KeyEnter))
	if m.screen != renameScreen {
		t.Fatal(m.View().Content)
	}
	drain(m, typeText(m, " "))
	if m.actionsOpen || m.input != " " {
		t.Fatal("space should be editable in a nickname")
	}
}

func TestFrameFitsTerminal(t *testing.T) {
	m, _ := setup(t)
	m.profiles[0].Nickname = strings.Repeat("家庭套餐", 14)
	m.profiles[0].Provider = "电信\x1b[2J"
	m.detail = m.profiles[0]
	m.input = m.detail.Nickname
	check := func() {
		t.Helper()
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != m.height {
			t.Fatalf("got %d lines, want %d", len(lines), m.height)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > m.width || strings.Contains(line, "\x1b[2J") {
				t.Fatalf("invalid row at %dx%d: %q", m.width, m.height, line)
			}
		}
	}
	for _, size := range [][2]int{{1, 1}, {12, 6}, {24, 10}, {36, 12}, {40, 16}, {71, 20}, {72, 20}, {80, 24}, {112, 28}} {
		m.width, m.height = size[0], size[1]
		for _, screen := range []screen{devicesScreen, profilesScreen, filterScreen, cardInfoScreen, notificationsScreen, detailScreen, confirmScreen, renameScreen} {
			m.screen = screen
			check()
			if screen == profilesScreen || screen == detailScreen {
				m.actionsOpen = true
				check()
				m.actionsOpen = false
			}
		}
		m.screen = profilesScreen
		m.startInstall(downloadOperation, activationPage)
		m.install.stage = lpa.DownloadStagePrepareDownload
		m.install.prompt = installPrompt{name: m.detail.Nickname, iccid: m.detail.ICCID, provider: m.detail.Provider}
		m.install.form.focus = confirmationField
		for _, page := range []installPage{activationPage, identityPage, progressPage, consentPage, codePage, matchingPage, outcomePage} {
			m.install.page = page
			check()
		}
		m.install = nil
	}
}

func TestListActionsPreserveSelectionAndRequireConsent(t *testing.T) {
	m, c := setup(t)
	drain(m, typeText(m, "D"))
	if m.screen != confirmScreen || m.action != disableAction || c.writes != 0 {
		t.Fatal(m.View().Content)
	}
	press(m, 'n')
	if m.screen != profilesScreen || c.writes != 0 {
		t.Fatal("cancel did not return to the list")
	}
	press(m, '/')
	typeText(m, "Travel")
	drain(m, press(m, tea.KeyEnter))
	press(m, tea.KeyEsc)
	if m.filter != "" || m.cursor != 1 {
		t.Fatal("clearing a filter lost the selected line")
	}
	press(m, tea.KeySpace)
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Quick actions", "Travel · …0002", "Enable profile", "Download with activation code", "EID"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in\n%s", want, view)
		}
	}
	press(m, 'e')
	if m.actionsOpen || m.screen != confirmScreen || m.detail.ICCID != c.rows[1].ICCID || c.writes != 0 {
		t.Fatal("menu did not confirm the selected line")
	}
	press(m, tea.KeyEsc)
	if m.screen != profilesScreen || m.cursor != 1 || c.writes != 0 {
		t.Fatal("cancel changed the selected line")
	}
	drain(m, press(m, 'e'))
	drain(m, press(m, 'y'))
	if c.writes != 1 || c.rows[1].State != sgp22.ProfileEnabled || m.cursor != 1 {
		t.Fatal("confirmed profile not active after refresh")
	}
}

func TestThemeFollowsTerminalBackground(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	m, _ := setup(t)
	if _, cmd := m.Update(tea.ColorProfileMsg{}); cmd == nil {
		t.Fatal("no background color request")
	}
	drain(m, press(m, tea.KeyEnter))
	dark := m.View().Content
	darkFields := strings.Join(m.infoLayout.lines, "\n")
	m.Update(tea.BackgroundColorMsg{Color: color.White})
	light := m.View().Content
	if dark == light || ansi.Strip(light) != ansi.Strip(dark) || m.theme != lightTheme || strings.Join(m.infoLayout.lines, "\n") == darkFields {
		t.Fatal("theme change did not preserve content")
	}
	m.Update(tea.BackgroundColorMsg{Color: color.Black})
	if m.View().Content != dark {
		t.Fatal("switching back to a dark background changed the view")
	}
	t.Setenv("NO_COLOR", "1")
	m, _ = setup(t)
	m.width = 40
	m.Update(tea.BackgroundColorMsg{Color: color.White})
	plain := m.View().Content
	if ansi.Strip(plain) != plain || !strings.Contains(plain, "▸ ● Home") || !strings.Contains(plain, "a Download") {
		t.Fatal(plain)
	}
}

func TestFilterAvailabilityMatchesMenu(t *testing.T) {
	m, _ := setup(t)
	m.stale = true
	drain(m, typeText(m, "/"))
	if m.screen != profilesScreen {
		t.Fatal("shortcut opened the filter before card state was verified")
	}
	drain(m, press(m, tea.KeySpace))
	drain(m, typeText(m, "/"))
	if !m.actionsOpen || m.screen != profilesScreen {
		t.Fatal("menu allowed filtering before card state was verified")
	}
	drain(m, press(m, tea.KeyEsc))
	drain(m, typeText(m, "r"))
	drain(m, press(m, tea.KeySpace))
	drain(m, typeText(m, "/"))
	if m.actionsOpen || m.screen != filterScreen {
		t.Fatal("filter unavailable after refresh")
	}
}
