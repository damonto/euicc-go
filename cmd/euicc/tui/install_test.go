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

func (c *installTestCard) FreeStorageBytes(context.Context) (uint64, error) { return 4096, nil }

func (c *installTestCard) Download(ctx context.Context, _ *lpa.ActivationCode, o *lpa.DownloadOptions) (*lpa.ProfileResult, error) {
	c.downloads++
	o.OnProgress(lpa.DownloadStageAuthenticateClient)
	if err := o.Confirm(ctx, &sgp22.ProfileInfo{ProfileName: "Travel", ServiceProviderName: "Sample"}, false); err != nil {
		return nil, err
	}
	code, err := o.GetConfirmationCode(ctx)
	if err != nil {
		return nil, err
	}
	if code != "01234" {
		return nil, errors.New("incorrect operator code")
	}
	return &lpa.ProfileResult{Installed: true}, &lpa.OperationError{Notification: errors.New("recipient offline")}
}

func (c *installTestCard) SendNotifications(context.Context) error { c.sends++; return nil }
func (c *installTestCard) DiscoverEvents(_ context.Context, host string, device lpa.DeviceInfo) ([]sgp22.EventEntry, error) {
	if host != "" || device.TAC != "01234567" {
		return nil, errors.New("unexpected discovery request")
	}
	return []sgp22.EventEntry{{Address: "nested.example", EventID: "first"}}, nil
}
func (c *installTestCard) ProcessEvent(_ context.Context, ev sgp22.EventEntry, _ *lpa.DownloadOptions) (*lpa.ProfileResult, error) {
	c.processed = append(c.processed, ev.EventID)
	if ev.EventID == "first" {
		return &lpa.ProfileResult{Events: []sgp22.EventEntry{{Address: "install.example", EventID: "second"}}}, nil
	}
	return &lpa.ProfileResult{Installed: true}, nil
}

// Execute commands the way the event loop does, with callbacks and keypresses
// handled on the test goroutine while the card worker waits for a reply.
type installHarness struct {
	t    *testing.T
	m    *model
	msgs chan tea.Msg
}

func newInstallHarness(t *testing.T, card app.Session, operation installOperation) *installHarness {
	m := newModel(t.Context(), nil)
	m.busy = ""
	m.conn.card = card
	page := activationPage
	if operation == discoveryOperation {
		page = serverPage
	}
	m.startInstall(operation, page)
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
	h := newInstallHarness(t, card, downloadOperation)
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
	if !h.m.install.outcome.Installed || h.m.install.pendingNotification() == nil || h.m.freeStorage == nil || *h.m.freeStorage != 4096 {
		t.Fatal(h.m.View().Content)
	}
	h.key("s")
	h.until(outcomePage)
	if card.downloads != 1 || card.sends != 1 || h.m.install.failure != nil || strings.Contains(h.m.View().Content, "pending") {
		t.Fatal(h.m.View().Content)
	}
}
func TestInteractiveInstallCancelAtConsent(t *testing.T) {
	for _, scenario := range []struct {
		key  string
		want error
	}{{"n", lpa.ErrRejected}, {"esc", context.Canceled}} {
		t.Run(scenario.key, func(t *testing.T) {
			h := newInstallHarness(t, &installTestCard{}, downloadOperation)
			h.begin()
			h.until(consentPage)
			h.key(scenario.key)
			h.until(outcomePage)
			if !errors.Is(h.m.install.failure, scenario.want) {
				t.Fatalf("got %v", h.m.install.failure)
			}
			if f := h.m.install; f.form != (downloadForm{}) || f.device.TAC != "" || f.prompt.reply != nil {
				t.Fatal("canceled install still holds inputs or a prompt")
			}
			if strings.Contains(h.m.View().Content, "Details") {
				t.Fatal(h.m.View().Content)
			}
		})
	}
}

func TestInstallIgnoresLateMessages(t *testing.T) {
	m, _ := setup(t)
	m.startInstall(downloadOperation, activationPage)
	for _, job := range []*installJob{nil, {}} {
		m.Update(installPrompt{job: job, page: codePage})
		m.Update(installFinished{job: job, outcome: lpa.ProfileResult{Installed: true}})
	}
	if m.install.page != activationPage || m.install.outcome.Installed || m.freeStorage == nil {
		t.Fatal("stale install messages changed a new form or the card state")
	}
}

func TestNotificationOutcomeKeepsDeliveryError(t *testing.T) {
	h := newInstallHarness(t, &installTestCard{}, downloadOperation)
	h.m.install.outcome.Installed = true
	h.m.install.failure = &lpa.OperationError{Notification: errors.New("recipient offline")}
	view := strings.ToLower(strings.Join(h.m.outcomeLines(80), "\n"))
	if strings.Count(view, "notification pending") != 1 || !strings.Contains(view, "recipient offline") {
		t.Fatal(view)
	}
}

func TestUncertainInstallRefreshesProfiles(t *testing.T) {
	m := newModel(t.Context(), nil)
	m.target = app.Target{Device: app.Device{Driver: app.DriverCCID, Device: "reader"}}
	m.install = &installFlow{page: outcomePage, failure: errors.Join(lpa.ErrStateUncertain, context.Canceled)}
	if title := m.outcomeLines(80)[0]; !strings.Contains(title, "Card state unconfirmed") {
		t.Fatalf("outcome title %q", title)
	}
	if cmd := m.installKey(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil || m.busy != openingCard || m.install != nil {
		t.Fatalf("expected to reopen card, busy=%q", m.busy)
	}
}

type waitingNotificationCard struct {
	installTestCard
	started chan struct{}
}

type failedRPMCard struct {
	installTestCard
	executionErr error
	runs         int
}

func (card *failedRPMCard) RunRPM(context.Context, *lpa.ActivationCode, lpa.DeviceInfo, lpa.RPMOptions) ([]lpa.RPMResult, error) {
	card.runs++
	return []lpa.RPMResult{{}}, &lpa.OperationError{Execution: card.executionErr, Notification: errors.New("recipient offline")}
}

func TestResendPreservesRPMFailure(t *testing.T) {
	card := &failedRPMCard{executionErr: errors.New("card declined RPM command")}
	h := newInstallHarness(t, card, rpmOperation)
	h.begin()
	h.until(outcomePage)
	if h.m.install.pendingNotification() == nil || !errors.Is(h.m.install.failure, card.executionErr) {
		t.Fatal(h.m.View().Content)
	}
	h.key("s")
	h.until(outcomePage)
	if card.runs != 1 || card.sends != 1 || len(h.m.install.outcome.RPM) != 1 ||
		!errors.Is(h.m.install.failure, card.executionErr) || errors.Is(h.m.install.failure, lpa.ErrNotificationPending) {
		t.Fatal(h.m.View().Content)
	}
}

func (c *waitingNotificationCard) SendNotifications(ctx context.Context) error {
	close(c.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestCancelNotificationResend(t *testing.T) {
	card := &waitingNotificationCard{started: make(chan struct{})}
	h := newInstallHarness(t, card, downloadOperation)
	h.m.install.page = outcomePage
	h.m.install.outcome.Installed = true
	h.m.install.failure = &lpa.OperationError{Notification: errors.New("recipient offline")}
	h.key("s")
	select {
	case <-card.started:
	case <-time.After(3 * time.Second):
		t.Fatal("notification delivery did not start")
	}
	h.key("esc")
	h.until(outcomePage)
	if h.m.install.pendingNotification() == nil {
		t.Fatal("canceled resend cleared the pending notification")
	}
}
func TestInteractiveDiscoveryFollowsSelectedEvents(t *testing.T) {
	card := &installTestCard{}
	h := newInstallHarness(t, card, discoveryOperation)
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
