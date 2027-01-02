package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

func TestDownloadSourcesAndProtectedFields(t *testing.T) {
	m, card := setup(t)
	press(m, 'a')
	f := m.install
	m.Update(tea.PasteMsg{Content: "LPA:1$mobile.example$ORDER-ABC$$1"})
	press(m, tea.KeyTab)
	press(m, tea.KeyTab)
	typeText(m, "54321")
	check := func(want ...string) {
		t.Helper()
		view := ansi.Strip(m.View().Content)
		for _, s := range want {
			if !strings.Contains(view, s) {
				t.Fatalf("missing %q in\n%s", s, view)
			}
		}
		for _, s := range []string{"ORDER-ABC", "54321", "87654321", "INVALID-SECRET"} {
			if strings.Contains(view, s) {
				t.Fatal("exposed a credential")
			}
		}
	}
	check("1/4", "Current line", "Home", "mobile.example", "Matching ID", "Required", "•••••")
	press(m, tea.KeyEnter)
	typeText(m, "87654321")
	check("2/4", "Activation code", "mobile.example", "••••••••")
	press(m, tea.KeyF2)
	check("Fixed eUICC")
	press(m, tea.KeyF3)
	if f.form.confirmation != "54321" || f.activation != nil {
		t.Fatal("return to the order lost the input or kept the previous request")
	}
	press(m, tea.KeyF3)
	check("2/4", "Card default", "••••••••")
	if f.form != (downloadForm{}) || f.host != "" || f.activation != nil {
		t.Fatal("switch to default retained credentials")
	}
	press(m, tea.KeyEsc)
	press(m, 'g')
	check("Default SM-DP+", "Card default")
	press(m, tea.KeyF3)
	m.Update(tea.PasteMsg{Content: "LPA:INVALID-SECRET"})
	check("Invalid activation code", "•")
	clearText(m)
	typeText(m, "g")
	if m.install.form.host != "g" || m.install.status != "" || card.writes != 0 {
		t.Fatal("typing in the address field triggered an action")
	}
}

func TestInstallScrollUsesVisibleColumn(t *testing.T) {
	m, _ := setup(t)
	m.startInstall(downloadOperation, consentPage)
	f := m.install
	f.prompt = installPrompt{
		text: "Confirm installation under the displayed policy?",
		name: "Travel", provider: "Operator", iccid: "8900000000000000005",
		policy: "Deletion prohibited", providerMessage: strings.Repeat("内容\x1b[2J", 220) + " ※",
	}
	for _, size := range [][2]int{{80, 24}, {40, 16}, {72, 20}, {100, 30}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		press(m, tea.KeyHome)
		start := m.View().Content
		if strings.Contains(start, "※") || !strings.Contains(start, "Confirm installation") {
			t.Fatal(start)
		}
		press(m, tea.KeyPgDown)
		if f.offset <= 1 {
			t.Fatal("did not advance by a page")
		}
		press(m, tea.KeyEnd)
		end := m.View().Content
		if !strings.Contains(end, "※") || strings.Contains(end, "\x1b[2J") {
			t.Fatal(end)
		}
		press(m, tea.KeyDown)
		if m.View().Content != end {
			t.Fatal("scroll passed the end of the operator message")
		}
		press(m, tea.KeyHome)
		if m.View().Content != start {
			t.Fatal("home did not restore consent text")
		}
	}
	f.page = outcomePage
	f.failure = &lpa.OperationError{Notification: errors.New(strings.Repeat("unavailable ", 180) + "※")}
	press(m, tea.KeyEnd)
	if !strings.Contains(m.View().Content, "※") {
		t.Fatal(m.View().Content)
	}
}

type downloadCard struct {
	*testCard
	receipt bool
}

func (c downloadCard) Download(ctx context.Context, _ *lpa.ActivationCode, o *lpa.DownloadOptions) (*lpa.ProfileResult, error) {
	p := c.rows[1]
	id, _ := sgp22.NewICCID(p.ICCID)
	o.OnProgress(lpa.DownloadStageAuthenticateClient)
	if err := o.Confirm(ctx, &sgp22.ProfileInfo{ICCID: id, ProfileName: p.Name, ServiceProviderName: "Carrier"}, true); err != nil {
		return nil, err
	}
	o.OnProgress(lpa.DownloadStagePrepareDownload)
	o.OnProgress(lpa.DownloadStageInstall)
	result := &lpa.ProfileResult{Installed: true}
	if c.receipt {
		result.Installation = &sgp22.LoadBoundProfilePackageResponse{Notification: &sgp22.NotificationMetadata{ICCID: id}}
	}
	return result, nil
}

func TestDownloadReviewAndReadback(t *testing.T) {
	for _, receipt := range []bool{false, true} {
		rows := []app.Profile{
			{Name: "Home", ICCID: "8900000000000000001", State: sgp22.ProfileEnabled},
			{Name: "Travel", ICCID: "8900000000000000002", State: sgp22.ProfileDisabled},
		}
		card := &testCard{rows: rows}
		h := newInstallHarness(t, downloadCard{card, receipt}, downloadOperation)
		m := h.m
		m.target = app.Target{Device: app.Device{Driver: app.DriverCCID, Device: "Reader"}}
		m.conn.backend = &testBackend{card: card}
		m.screen, m.profiles = profilesScreen, rows[:1]
		m.setFilter("Home")
		h.begin()
		h.until(consentPage)
		preview := m.View().Content
		for _, s := range []string{"3/4", "Travel", "Carrier", rows[1].ICCID, "example.com"} {
			if !strings.Contains(preview, s) {
				t.Fatal(preview)
			}
		}
		h.key("y")
		h.until(consentPage)
		if !strings.Contains(m.View().Content, "Confirm installation") || m.install.profile.ICCID != rows[1].ICCID {
			t.Fatal("lost second consent or profile identity")
		}
		h.key("y")
		h.until(outcomePage)
		if view := m.View().Content; !strings.Contains(view, "4/4") || !strings.Contains(view, "Profile installed") || !strings.Contains(view, rows[1].ICCID) {
			t.Fatal(view)
		}
		if strings.Contains(m.View().Content, "Delivered") != receipt {
			t.Fatal("delivery state does not match the receipt")
		}
		drain(m, press(m, tea.KeyEnter))
		if m.install != nil || m.screen != profilesScreen || m.filter != "" || m.cursor != 1 || card.writes != 0 || m.profiles[m.cursor].State != sgp22.ProfileDisabled {
			t.Fatalf("did not return to the newly installed profile without switching: %s", m.View().Content)
		}
	}
}
