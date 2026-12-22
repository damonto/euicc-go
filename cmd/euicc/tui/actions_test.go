package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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
	for _, size := range [][2]int{{36, 12}, {80, 24}, {112, 28}} {
		m.width, m.height = size[0], size[1]
		for _, screen := range []screen{devicesScreen, profilesScreen, cardInfoScreen, notificationsScreen} {
			m.screen = screen
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != m.height {
				t.Fatalf("got %d lines, want %d", len(lines), m.height)
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > m.width {
					t.Fatalf("%q exceeds width %d", line, m.width)
				}
			}
		}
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
