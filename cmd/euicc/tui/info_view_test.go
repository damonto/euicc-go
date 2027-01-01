package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

func TestScrollProfileDetails(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := newModel(t.Context(), nil)
	m.screen, m.busy, m.width, m.height = detailScreen, "", 18, 10
	m.detail = app.Profile{ICCID: "89012345678901234567", Name: "Home", ISDPAID: strings.Repeat("0123", 20) + "ABCD"}
	begin := m.View().Content
	if strings.Contains(begin, "ABCD") {
		t.Fatal("unexpected end of profile in first page")
	}
	press(m, tea.KeyPgDown)
	if m.infoOffset <= 1 || m.View().Content == begin {
		t.Fatal("page down did not advance")
	}
	press(m, tea.KeyPgUp)
	if m.View().Content != begin {
		t.Fatal("page up did not restore first page")
	}
	press(m, tea.KeyEnd)
	end := m.View().Content
	if !strings.Contains(end, "ABCD") {
		t.Fatalf("missing end of wrapped AID: %s", end)
	}
	for _, line := range strings.Split(end, "\n") {
		if ansi.StringWidth(line) > m.width {
			t.Fatalf("line exceeds screen width: %q", line)
		}
	}
	press(m, tea.KeyDown)
	if m.View().Content != end {
		t.Fatal("scrolled beyond end")
	}
	press(m, tea.KeyUp)
	if m.View().Content == end {
		t.Fatal("up did not scroll")
	}
	press(m, tea.KeyHome)
	if m.View().Content != begin {
		t.Fatal("home did not return to start")
	}
}

func TestCardInfoDisplaysReadErrorOnce(t *testing.T) {
	m, _ := setup(t)
	m.screen = cardInfoScreen
	const message = "EID: reader unavailable"
	m.notice = message
	cardInfoRead{ReadErrors: []string{message}}.apply(m, nil)
	if view := m.View().Content; strings.Count(view, message) != 1 {
		t.Fatal(view)
	}
	m.notice = "unexpected failure"
	cardInfoRead{}.apply(m, nil)
	if !strings.Contains(m.View().Content, m.notice) || m.notice == "" {
		t.Fatal(m.View().Content)
	}
}

func TestCardInfoScrollResetsOnOpen(t *testing.T) {
	m, c := setup(t)
	m.conn.card = &localCard{testCard: c}
	m.width, m.height = 22, 11
	drain(m, typeText(m, "i"))
	begin := m.View().Content
	press(m, tea.KeyEnd)
	if m.infoOffset == 0 || begin == m.View().Content {
		t.Fatal("card details did not scroll")
	}
	press(m, tea.KeyEscape)
	drain(m, typeText(m, "i"))
	if m.infoOffset != 0 || m.View().Content != begin {
		t.Fatal("reopened card details did not start at the top")
	}
}
