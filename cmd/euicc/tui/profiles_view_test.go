package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/sgp22"
)

func TestProfileWorkspaceFollowsSelection(t *testing.T) {
	m := newModel(t.Context(), nil)
	m.screen, m.busy = profilesScreen, ""
	for i := range 20 {
		m.profiles = append(m.profiles, app.Profile{
			Name: fmt.Sprintf("家庭 %02d", i), State: sgp22.ProfileDisabled,
			Provider: "Example", ICCID: fmt.Sprintf("8900000000000000%04d", i),
		})
	}
	m.cursor = 17
	for _, width := range []int{42, 80, 100} {
		lines := m.profilePane(width, 10)
		body := strings.Join(lines, "\n")
		for _, line := range lines {
			if ansi.StringWidth(line) > width {
				t.Errorf("width %d: line overflows: %q", width, line)
			}
		}
		if len(lines) > 10 || !strings.Contains(body, "家庭 17") || strings.Contains(body, "家庭 00") {
			t.Errorf("width %d: wrong viewport: %s", width, body)
		}
		if got := strings.Contains(body, "Selected profile"); got != (width >= 68) {
			t.Errorf("width %d: inspector visibility %t", width, got)
		}
		if width >= 68 && !strings.Contains(body, m.profiles[m.cursor].ICCID) {
			t.Errorf("width %d: missing full ICCID: %s", width, body)
		}
	}
}

func TestProfileFilterPreviewsWithoutCommitting(t *testing.T) {
	m := newModel(t.Context(), nil)
	m.screen, m.busy, m.input = filterScreen, "", "work"
	m.profiles = []app.Profile{
		{Name: "Home", State: sgp22.ProfileEnabled}, {Nickname: "Work", State: sgp22.ProfileDisabled},
	}
	body := strings.Join(m.profilePane(80, 12), "\n")
	if !strings.Contains(body, "Work") || strings.Contains(body, "Home") || m.filter != "" {
		t.Fatal(body)
	}
}

func TestCompactProfileSwitchShowsBothIdentities(t *testing.T) {
	m, _ := setup(t)
	m.screen, m.action, m.detail = confirmScreen, enableAction, m.profiles[1]
	body := strings.Join(m.profilePane(37, 8), "\n")
	for _, want := range []string{"Enable", "Travel", "Home", m.profiles[0].ICCID, m.profiles[1].ICCID} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in confirmation:\n%s", want, body)
		}
	}
}

func TestInspectorWaitsForCurrentSelection(t *testing.T) {
	m := newModel(t.Context(), nil)
	m.screen, m.busy, m.width, m.height = profilesScreen, "", 100, 30
	m.profiles = []app.Profile{{ICCID: "111", Name: "First"}, {ICCID: "222", Name: "Second"}}
	card := &testCard{rows: append([]app.Profile(nil), m.profiles...)}
	card.rows[0].Metadata = &app.ProfileMetadata{IconType: "FIRST_ICON"}
	card.rows[1].Metadata = &app.ProfileMetadata{IconType: "SECOND_ICON", IconBase64: new(strings.Repeat("A", 1200) + "TAIL")}
	m.conn.card = card
	first := m.syncInspector()
	if first == nil {
		t.Fatal("first selection did not start a read")
	}
	if cmd := press(m, tea.KeyDown); cmd != nil {
		t.Fatal("started concurrent request")
	}
	_, next := m.Update(first())
	if next == nil {
		t.Fatal("selection changed during read without a follow-up")
	}
	view := m.View().Content
	if strings.Contains(view, "FIRST_ICON") || !strings.Contains(view, "222") {
		t.Fatalf("stale selection: %s", view)
	}
	drain(m, next)
	view = m.View().Content
	if !strings.Contains(view, "SECOND_ICON") || strings.Contains(view, "FIRST_ICON") {
		t.Fatalf("details: %s", view)
	}
	if strings.Contains(view, "TAIL") {
		t.Fatal("long metadata did not overflow inspector")
	}
	press(m, tea.KeyPgDown)
	if !strings.Contains(m.View().Content, "TAIL") {
		t.Fatal("could not page through full details")
	}
	drain(m, press(m, tea.KeyUp))
	if strings.Contains(m.View().Content, "TAIL") || m.inspector.offset != 0 {
		t.Fatal("selection retained previous page")
	}
}
