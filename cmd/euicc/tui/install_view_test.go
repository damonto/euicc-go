package tui

import (
	"strings"
	"testing"

	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

func TestCompactInstallPane(t *testing.T) {
	m := newModel(t.Context(), nil)
	m.install = &installFlow{page: progressPage, stage: lpa.DownloadStageInstall}
	if lines := m.installPane(24, 1); len(lines) != 1 || !strings.Contains(lines[0], string(lpa.DownloadStageInstall)) {
		t.Fatalf("short progress pane hid the active stage: %q", lines)
	}
	m.install = &installFlow{page: eventsPage, cursor: 2, outcome: lpa.ProfileResult{Events: []sgp22.EventEntry{
		{Address: "one.example"}, {Address: "two.example"}, {Address: "three.example"},
	}}}
	lines := m.installPane(24, 2)
	if len(lines) != 2 || !strings.Contains(lines[1], "three.example") {
		t.Fatalf("short event list hid the selected server: %q", lines)
	}
}

func TestInstallPaneMasksInputs(t *testing.T) {
	m := newModel(t.Context(), nil)
	for _, page := range []installPage{activationPage, identityPage, codePage} {
		m.install = &installFlow{page: page, input: "example-secret"}
		if page == activationPage {
			m.install.form.matching = "example-secret"
		}
		body := strings.Join(m.installPane(60, 10), "\n")
		if strings.Contains(body, "example-secret") || !strings.Contains(body, "•") {
			t.Errorf("unmasked or missing input on page %d: %q", page, body)
		}
	}
}
