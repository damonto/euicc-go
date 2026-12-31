package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

type installTestCard struct {
	app.Session
	downloads, sends int
	processed        []string
}

func (c *installTestCard) FreeStorageBytes() (uint64, error) { return 4096, nil }

func (c *installTestCard) Download(ctx context.Context, _ string, o *lpa.DownloadOptions, rpm lpa.RPMOptions) (app.InstallResult, error) {
	c.downloads++
	o.OnProgress(lpa.DownloadStageAuthenticateClient)
	if err := o.Confirm(ctx, &sgp22.ProfileInfo{ProfileName: "Travel", ServiceProviderName: "Sample"}, false); err != nil {
		return app.InstallResult{}, err
	}
	code, err := o.GetConfirmationCode(ctx)
	if err != nil {
		return app.InstallResult{}, err
	}
	if code != "01234" {
		return app.InstallResult{}, errors.New("incorrect operator code")
	}
	return app.InstallResult{Installed: true, NotificationPending: true}, lpa.ErrNotificationPending
}

func (c *installTestCard) SendNotifications(context.Context) error { c.sends++; return nil }
func (c *installTestCard) DiscoverEvents(_ context.Context, host string, device lpa.DeviceInfo) ([]sgp22.EventEntry, error) {
	if host != "" || device.TAC != "01234567" {
		return nil, errors.New("unexpected discovery request")
	}
	return []sgp22.EventEntry{{Address: "nested.example", EventID: "first"}}, nil
}
func (c *installTestCard) ProcessEvent(_ context.Context, ev sgp22.EventEntry, _ *lpa.DownloadOptions, _ lpa.RPMOptions) ([]sgp22.EventEntry, app.InstallResult, error) {
	c.processed = append(c.processed, ev.EventID)
	if ev.EventID == "first" {
		return []sgp22.EventEntry{{Address: "install.example", EventID: "second"}}, app.InstallResult{}, nil
	}
	return nil, app.InstallResult{Installed: true}, nil
}

// Execute commands the way the event loop does, with callbacks and keypresses
// handled on the test goroutine while the card worker waits for a reply.
type installHarness struct {
	t    *testing.T
	m    *model
	msgs chan tea.Msg
}

func newInstallHarness(t *testing.T, card app.Session, discovery bool) *installHarness {
	m := newModel(nil)
	m.busy = ""
	m.conn.card = card
	m.startInstall(discovery)
	t.Cleanup(m.cancelInstall)
	return &installHarness{t: t, m: m, msgs: make(chan tea.Msg, 16)}
}
func (h *installHarness) submit(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if cmds, ok := msg.(tea.BatchMsg); ok {
			for _, child := range cmds {
				h.submit(child)
			}
		} else if msg != nil {
			h.msgs <- msg
		}
	}()
}
func (h *installHarness) key(key string) {
	h.t.Helper()
	var k tea.KeyPressMsg
	switch key {
	case "enter":
		k.Code = tea.KeyEnter
	case "esc":
		k.Code = tea.KeyEsc
	default:
		k.Code = []rune(key)[0]
		k.Text = key
	}
	h.submit(h.m.installUpdate(k))
}
func (h *installHarness) until(p installPage) {
	h.t.Helper()
	deadline := time.After(3 * time.Second)
	for h.m.install.page != p {
		select {
		case msg := <-h.msgs:
			h.submit(h.m.installUpdate(msg))
		case <-deadline:
			h.t.Fatalf("waiting for page %v: %s", p, h.m.View().Content)
		}
	}
}
func (h *installHarness) begin() {
	h.t.Helper()
	f := h.m.install
	if f.page == activationPage {
		const ac = "LPA:1$example.com$MATCH"
		h.m.installUpdate(tea.PasteMsg{Content: ac})
		if strings.Contains(h.m.View().Content, ac) {
			h.t.Fatal("activation code visible")
		}
	}
	h.key("enter")
	h.m.installUpdate(tea.PasteMsg{Content: "01234567"})
	h.key("enter")
}
func TestInteractiveInstallAndPendingNotification(t *testing.T) {
	card := &installTestCard{}
	h := newInstallHarness(t, card, false)
	h.begin()
	h.until(consentPage)
	if !strings.Contains(h.m.View().Content, "Travel") {
		t.Fatal("missing install metadata")
	}
	h.key("y")
	h.until(codePage)
	h.m.installUpdate(tea.PasteMsg{Content: "01234"})
	if strings.Contains(h.m.View().Content, "01234") {
		t.Fatal("operator code visible")
	}
	h.key("enter")
	h.until(outcomePage)
	if !h.m.install.outcome.Installed || !h.m.install.outcome.NotificationPending || h.m.freeStorage == nil || *h.m.freeStorage != 4096 {
		t.Fatal(h.m.View().Content)
	}
	h.key("s")
	h.until(outcomePage)
	if card.downloads != 1 || card.sends != 1 || h.m.install.outcome.NotificationPending || strings.Contains(h.m.View().Content, "pending") {
		t.Fatal(h.m.View().Content)
	}
}
func TestInteractiveInstallCancelAtConsent(t *testing.T) {
	for _, scenario := range []struct {
		key  string
		want error
	}{{"n", lpa.ErrRejected}, {"esc", context.Canceled}} {
		t.Run(scenario.key, func(t *testing.T) {
			h := newInstallHarness(t, &installTestCard{}, false)
			h.begin()
			h.until(consentPage)
			h.key(scenario.key)
			h.until(outcomePage)
			if !errors.Is(h.m.install.failure, scenario.want) {
				t.Fatalf("got %v", h.m.install.failure)
			}
			if strings.Contains(h.m.View().Content, "Details") {
				t.Fatal(h.m.View().Content)
			}
		})
	}
}

func TestNotificationOutcomeKeepsDeliveryError(t *testing.T) {
	h := newInstallHarness(t, &installTestCard{}, false)
	h.m.install.outcome = app.InstallResult{Installed: true, NotificationPending: true}
	h.m.install.failure = errors.Join(lpa.ErrNotificationPending, errors.New("recipient offline"))
	view := strings.ToLower(strings.Join(h.m.outcomeLines(80), "\n"))
	if strings.Count(view, "notification pending") != 1 || !strings.Contains(view, "recipient offline") {
		t.Fatal(view)
	}
}

type waitingNotificationCard struct {
	installTestCard
	started chan struct{}
}

func (c *waitingNotificationCard) SendNotifications(ctx context.Context) error {
	close(c.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestCancelNotificationResend(t *testing.T) {
	card := &waitingNotificationCard{started: make(chan struct{})}
	h := newInstallHarness(t, card, false)
	h.m.install.page = outcomePage
	h.m.install.outcome = app.InstallResult{Installed: true, NotificationPending: true}
	h.key("s")
	select {
	case <-card.started:
	case <-time.After(3 * time.Second):
		t.Fatal("notification delivery did not start")
	}
	h.key("esc")
	h.until(outcomePage)
	if !h.m.install.outcome.NotificationPending {
		t.Fatal("canceled resend cleared the pending notification")
	}
}
func TestInteractiveDiscoveryFollowsSelectedEvents(t *testing.T) {
	card := &installTestCard{}
	h := newInstallHarness(t, card, true)
	h.begin()
	for _, id := range []string{"first", "second"} {
		h.until(eventsPage)
		if !strings.Contains(h.m.View().Content, id) {
			t.Fatal(h.m.View().Content)
		}
		h.key("enter")
	}
	h.until(outcomePage)
	if !h.m.install.outcome.Installed || strings.Join(card.processed, ",") != "first,second" {
		t.Fatal(h.m.View().Content)
	}
}
