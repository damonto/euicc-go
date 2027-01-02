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
		if got := strings.Contains(body, "Identity"); got != (width >= 68) {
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

func TestRefreshRebuildsFilterAndTracksICCID(t *testing.T) {
	m, c := setup(t)
	c.rows[0].Provider, c.rows[1].Provider = "Line", "Line"
	drain(m, press(m, 'r'))
	press(m, '/')
	typeText(m, "LINE")
	drain(m, press(m, tea.KeyEnter))
	drain(m, press(m, tea.KeyDown))
	selected := c.rows[1].ICCID

	c.rows[0], c.rows[1] = c.rows[1], c.rows[0]
	c.rows[0].Nickname = "New nickname"
	drain(m, press(m, 'r'))
	p, ok := m.selectedProfile()
	if !ok || p.ICCID != selected || m.cursor != 0 || p.Nickname != "New nickname" {
		t.Fatal("filtered refresh did not follow the updated profile")
	}
	c.rows[0].Provider = "Other"
	drain(m, press(m, 'r'))
	if p, ok := m.selectedProfile(); !ok || p.ICCID != c.rows[1].ICCID || len(m.visible()) != 1 {
		t.Fatal("filtered refresh kept a profile that no longer matched")
	}
	c.rows = nil
	drain(m, press(m, 'r'))
	if _, ok := m.selectedProfile(); ok || press(m, tea.KeyEnter) != nil {
		t.Fatal("empty refresh retained a selectable profile")
	}
}

func TestUnknownStateDoesNotOfferSwitch(t *testing.T) {
	m, c := setup(t)
	c.rows = c.rows[:1]
	c.rows[0].State = sgp22.ProfileStateUnknown
	drain(m, press(m, 'r'))
	if view := m.View().Content; !strings.Contains(view, "Unknown") || strings.Contains(view, "0 enabled") {
		t.Fatal(view)
	}
	press(m, 'e')
	typeText(m, "D")
	if m.screen != profilesScreen || c.writes != 0 {
		t.Fatal("switch offered without a known profile state")
	}
	press(m, 'a')
	if !strings.Contains(m.View().Content, "Status unavailable") {
		t.Fatal(m.View().Content)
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
	card.rows[0].Metadata = &app.ProfileMetadata{Owner: &app.ProfileOwner{MCC: "310"}}
	card.rows[1].Metadata = &app.ProfileMetadata{Owner: &app.ProfileOwner{MCC: "440"}, IconBase64: new(strings.Repeat("A", 3200) + "TAIL")}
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
	if strings.Contains(view, "310") || !strings.Contains(view, "222") {
		t.Fatalf("stale selection: %s", view)
	}
	drain(m, next)
	view = m.View().Content
	if !strings.Contains(view, "440") || strings.Contains(view, "310") {
		t.Fatalf("details: %s", view)
	}
	press(m, tea.KeyPgDown)
	if m.View().Content != view || strings.Contains(view, "AAAA") || strings.Contains(view, "base64") {
		t.Fatal("raw icon leaked into the preview")
	}
	drain(m, press(m, tea.KeyEnter))
	press(m, 'r')
	if page := m.View().Content; !strings.Contains(page, "Icon (base64)") || !strings.Contains(page, "AAAA") {
		t.Fatal("raw data shortcut did not reach the full icon")
	}
	press(m, tea.KeyEnd)
	if !strings.Contains(m.View().Content, "TAIL") {
		t.Fatal("could not page through full details")
	}
	drain(m, press(m, tea.KeyEsc))
	drain(m, press(m, tea.KeyUp))
	if !strings.Contains(m.View().Content, "310") || strings.Contains(m.View().Content, "440") || m.inspector.offset != 0 {
		t.Fatal("selection retained previous page")
	}
}

func TestInspectorPageBoundsAndSelection(t *testing.T) {
	m, c := setup(t)
	m.width, m.height = 76, 15
	c.rows[1].Provider = strings.Repeat("International provider ", 11) + "END"
	c.rows[1].Metadata = &app.ProfileMetadata{PolicyRules: &app.PolicyRules{DeletionNotAllowed: true}}
	drain(m, press(m, tea.KeyDown))
	start := m.View().Content
	if !strings.Contains(start, "PgUp/PgDn") || strings.Contains(start, "deletion not allowed") {
		t.Fatal(start)
	}
	for range 10 {
		press(m, tea.KeyPgDown)
	}
	end := m.View().Content
	if !strings.Contains(end, "deletion not allowed") {
		t.Fatal(end)
	}
	press(m, tea.KeyPgUp)
	if m.View().Content == end {
		t.Fatal("repeated page down overshot the summary")
	}
	press(m, tea.KeyPgDown)
	drain(m, press(m, tea.KeyUp))
	if m.inspector.offset != 0 || !strings.Contains(m.View().Content, c.rows[0].ICCID) {
		t.Fatal("selection retained the previous scroll position")
	}
}

func TestInspectorIgnoresDuplicateReplies(t *testing.T) {
	m, c := setup(t)
	cmd := press(m, tea.KeyDown)
	if cmd == nil {
		t.Fatal("expected a new preview")
	}
	reply := cmd()
	m.Update(reply)
	if _, cmd := m.Update(reply); cmd != nil {
		t.Fatal("duplicate preview triggered an extra read")
	}
	next := press(m, tea.KeyUp)
	if next == nil {
		t.Fatal("expected a preview for the previous row")
	}
	if _, cmd := m.Update(reply); cmd != nil {
		t.Fatal("old preview interrupted the new request")
	}
	drain(m, next)
	if r := m.inspector.result; r.id != c.rows[0].ICCID || r.err != nil {
		t.Fatal("the current preview was lost")
	}
}

func TestInspectorOnlyReadsWhenVisible(t *testing.T) {
	m, _ := setup(t)
	m.width, m.height = 72, 10
	m.setFilter("890")
	if cmd := press(m, tea.KeyDown); cmd != nil || strings.Contains(m.View().Content, "Reading details") {
		t.Fatal("filter row left insufficient space for a preview")
	}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 72, Height: 11})
	if cmd == nil || !strings.Contains(m.View().Content, "Reading details") {
		t.Fatal("preview failed to appear after resize")
	}
	drain(m, cmd)
}

// Each iteration moves down and back, including both simulated reads and redraws.
func BenchmarkProfileBrowse(b *testing.B) {
	m := newModel(b.Context(), nil)
	defer m.cancel()
	m.width, m.height, m.theme = 80, 24, darkTheme
	m.busy, m.screen = "", profilesScreen
	m.target = app.Target{Device: app.Device{Driver: app.DriverCCID, Device: "Reader"}}
	m.freeStorage = new(uint64(8192))
	m.eid = "89012345678012345678901234567890"
	for i := range 30 {
		m.profiles = append(m.profiles, app.Profile{
			Name: fmt.Sprintf("Mobile %d", i), Provider: "Network", State: sgp22.ProfileDisabled,
			ICCID: fmt.Sprintf("8900000000000000%04d", i),
		})
	}
	m.conn.card = &testCard{rows: m.profiles}
	m.setFilter("network")
	if len(m.visible()) != 30 {
		b.Fatal("incorrect profile count")
	}
	drain(m, m.syncInspector())
	b.ReportAllocs()
	for b.Loop() {
		drain(m, press(m, tea.KeyDown))
		_ = m.View().Content
		drain(m, press(m, tea.KeyUp))
		_ = m.View().Content
	}
}
