package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

type testCard struct {
	app.Session
	rows           []app.Profile
	writes, closes int
	failRead       bool
}

func (c *testCard) FreeStorageBytes(context.Context) (uint64, error) { return 8192, nil }
func (c *testCard) EID(context.Context) (string, error) {
	return "89012345678012345678901234567890", nil
}
func (c *testCard) Profiles(context.Context) ([]app.Profile, error) {
	if c.failRead {
		return nil, errors.New("no channel")
	}
	return slices.Clone(c.rows), nil
}
func (c *testCard) Profile(ctx context.Context, id string) (app.Profile, error) {
	for _, p := range c.rows {
		if p.ICCID == id {
			return p, nil
		}
	}
	return app.Profile{}, errors.New("missing profile")
}
func (c *testCard) Switch(_ context.Context, id string, enable bool) (*byte, error) {
	c.writes++
	for i, p := range c.rows {
		if p.ICCID == id && enable {
			c.rows[i].State = sgp22.ProfileEnabled
		} else {
			c.rows[i].State = sgp22.ProfileDisabled
		}
	}
	return nil, nil
}
func (c *testCard) Rename(ctx context.Context, id, name string) error {
	c.writes++
	for i, p := range c.rows {
		if p.ICCID == id {
			c.rows[i].Nickname = name
		}
	}
	slices.Reverse(c.rows)
	return nil
}
func (c *testCard) Close() error { c.closes++; return nil }

type testBackend struct {
	card    *testCard
	devices []app.Device
	err     error
	target  app.Target
}

func (b *testBackend) Discover(context.Context) ([]app.Device, error) { return b.devices, b.err }
func (b *testBackend) Open(ctx context.Context, t app.Target) (app.Session, error) {
	b.target = t
	return b.card, nil
}

func drain(m *model, cmd tea.Cmd) {
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
}
func press(m *model, key rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: key})
	return cmd
}
func typeText(m *model, text string) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Text: text, Code: []rune(text)[0]})
	return cmd
}

func clearText(m *model) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	return cmd
}

func setup(t *testing.T) (*model, *testCard) {
	t.Helper()
	card := &testCard{rows: []app.Profile{
		{ICCID: "8900000000000000001", Name: "Home", State: sgp22.ProfileEnabled},
		{ICCID: "8900000000000000002", Name: "Travel", State: sgp22.ProfileDisabled},
	}}
	m := newModel(t.Context(), &testBackend{devices: []app.Device{{Driver: "ccid", Device: "Reader 0"}}, card: card})
	drain(m, m.Init())
	if m.screen != profilesScreen || len(m.profiles) != 2 {
		t.Fatalf("initial card view: %s", m.View().Content)
	}
	return m, card
}

func TestRSPVersionSurvivesReconnectAndDeviceChange(t *testing.T) {
	b := &testBackend{card: &testCard{}}
	m := newModel(t.Context(), b)
	defer m.cancel()
	m.version = lpa.V3
	for _, reader := range []string{"first", "first", "second"} {
		b.target = app.Target{}
		if m.target.Device.Device == reader {
			drain(m, typeText(m, "r"))
		} else {
			drain(m, m.choose(app.Device{Driver: "ccid", Device: reader}))
		}
		if b.target.Version != lpa.V3 || b.target.Device.Device != reader {
			t.Fatalf("opening %s with RSP v3 got %+v", reader, b.target)
		}
	}
}

func TestV3ActionsRequireOptIn(t *testing.T) {
	m, _ := setup(t)
	defer m.cancel()
	m.detail = app.Profile{TransferSupported: true, RPMPollingAddress: "dp.example"}
	for _, tc := range []struct {
		screen screen
		keys   string
	}{{profilesScreen, "tuv"}, {detailScreen, "tu"}} {
		m.screen = tc.screen
		for _, key := range tc.keys {
			m.version, m.notice = lpa.V2, ""
			if cmd := press(m, key); cmd != nil || m.install != nil || !strings.Contains(m.notice, "--rsp-version v3") {
				t.Fatalf("v2 key %c: notice %q, flow %v", key, m.notice, m.install)
			}
			m.version = lpa.V3
			press(m, key)
			if m.install == nil {
				t.Fatalf("v3 key %c did not start a workflow", key)
			}
			m.install = nil
		}
	}
}

func TestDiscoveryActionStartsWithV2(t *testing.T) {
	m, _ := setup(t)
	defer m.cancel()
	m.screen, m.version = profilesScreen, lpa.V2
	press(m, 's')
	if m.install == nil || m.install.operation != discoveryOperation {
		t.Fatal("v2 discovery action did not start")
	}
}

func TestSwitchConfirmationAndReadbackFailure(t *testing.T) {
	m, card := setup(t)
	drain(m, press(m, tea.KeyDown))
	drain(m, press(m, tea.KeyEnter))
	drain(m, typeText(m, "e"))
	if !strings.Contains(m.View().Content, card.rows[0].ICCID) || !strings.Contains(m.View().Content, card.rows[1].ICCID) {
		t.Fatalf("confirmation missing current or target ICCID: %s", m.View().Content)
	}
	drain(m, press(m, tea.KeyEscape))
	if m.screen != detailScreen || card.writes != 0 {
		t.Fatal("cancel submitted change")
	}
	drain(m, typeText(m, "e"))
	card.failRead = true
	submit := typeText(m, "y")
	if repeat := typeText(m, "y"); repeat != nil {
		t.Fatal("duplicate submission")
	}
	drain(m, submit)
	if !m.stale || m.conn.card != nil || card.closes != 1 || card.writes != 1 || !strings.Contains(m.View().Content, "status unverified") {
		t.Fatalf("failed readback: %s", m.View().Content)
	}
	card.failRead = false
	drain(m, typeText(m, "r"))
	if m.stale || card.writes != 1 || m.profiles[m.cursor].ICCID != card.rows[1].ICCID || m.profiles[m.cursor].State != sgp22.ProfileEnabled {
		t.Fatal("refresh lost target or repeated write")
	}
}

type lostReplyCard struct{ *testCard }

func (c lostReplyCard) Rename(ctx context.Context, id, name string) error {
	if err := c.testCard.Rename(ctx, id, name); err != nil {
		return err
	}
	return errors.New("response lost")
}

func TestWriteErrorRefreshesActualCardState(t *testing.T) {
	m, card := setup(t)
	m.conn.card = lostReplyCard{card}
	m.detail = m.profiles[0]
	drain(m, m.write(renameAction, "New name"))
	if m.screen != profilesScreen || m.stale || card.writes != 1 || m.visible()[m.cursor].Nickname != "New name" || !strings.Contains(m.notice, "response lost") {
		t.Fatal(m.View().Content)
	}
}

func TestQuitBeforeQueuedWrite(t *testing.T) {
	m, card := setup(t)
	m.detail = m.profiles[0]
	write := m.write(renameAction, "New name")
	typeText(m, "q")
	r := write().(foregroundReply)
	if !errors.Is(r.err, context.Canceled) || card.writes != 0 {
		t.Fatalf("queued write after quit: writes=%d, err=%v", card.writes, r.err)
	}
}

type waitingDiscovery struct {
	testBackend
	started chan struct{}
}

func (b *waitingDiscovery) Discover(ctx context.Context) ([]app.Device, error) {
	close(b.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestQuitCancelsDeviceScan(t *testing.T) {
	b := &waitingDiscovery{started: make(chan struct{})}
	m := newModel(t.Context(), b)
	defer m.cancel()
	done := make(chan tea.Msg, 1)
	scan := m.Init()
	go func() { done <- scan() }()
	<-b.started
	if cmd := typeText(m, "q"); cmd != nil {
		t.Fatal("quit before discovery completed")
	}
	select {
	case r := <-done:
		_, cmd := m.Update(r)
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatal("did not quit after canceling discovery")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("discovery did not receive cancellation")
	}
}

func TestRenamePreservesIdentityAndQuitWaits(t *testing.T) {
	m, card := setup(t)
	id := m.profiles[0].ICCID
	drain(m, press(m, tea.KeyEnter))
	drain(m, typeText(m, "n"))
	drain(m, typeText(m, "家庭"))
	drain(m, press(m, tea.KeyEnter))
	if m.profiles[m.cursor].ICCID != id || m.profiles[m.cursor].Nickname != "家庭" {
		t.Fatalf("lost selection after rename: %s", m.View().Content)
	}
	reading := typeText(m, "r")
	if quit := typeText(m, "q"); quit != nil {
		t.Fatal("quit before read finished")
	}
	_, quit := m.Update(reading())
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatal("queued quit missing")
	}
	if err := m.conn.shutdown(); err != nil || card.closes != 1 {
		t.Fatalf("close count %d, err %v", card.closes, err)
	}
}

func TestManualQMIAndSlot(t *testing.T) {
	b := &testBackend{card: &testCard{}, err: errors.New("pcsc offline")}
	m := newModel(t.Context(), b)
	drain(m, m.Init())
	if m.screen != devicesScreen || !strings.Contains(m.View().Content, "pcsc offline") {
		t.Fatal(m.View().Content)
	}
	drain(m, typeText(m, "m"))
	drain(m, typeText(m, "2"))
	drain(m, typeText(m, "/dev/cdc-wdm0"))
	drain(m, press(m, tea.KeyEnter))
	if m.screen != slotScreen || m.input != "1" {
		t.Fatal(m.View().Content)
	}
	drain(m, m.key(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}))
	drain(m, typeText(m, "9"))
	drain(m, press(m, tea.KeyEnter))
	if b.target.Driver != "" || m.screen != slotScreen {
		t.Fatal("invalid slot connected")
	}
	drain(m, m.key(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}))
	drain(m, typeText(m, "2"))
	drain(m, press(m, tea.KeyEnter))
	if b.target.Driver != app.DriverQMI || b.target.Device.Device != "/dev/cdc-wdm0" || b.target.Slot != 2 {
		t.Fatalf("wrong target: %+v", b.target)
	}
}

func (b *testBackend) PreviewProfiles(context.Context, app.Target) ([]app.ActiveProfile, error) {
	return nil, nil
}

func TestLateForegroundReplyKeepsCurrentSelection(t *testing.T) {
	m, _ := setup(t)
	first := m.readProfile(m.profiles[0].ICCID)()
	second := m.readProfile(m.profiles[1].ICCID)
	_, next := m.Update(first)
	drain(m, next)
	if m.screen != profilesScreen || m.busy == "" {
		t.Fatal("old detail reply interrupted the current request")
	}
	drain(m, second)
	if m.screen != detailScreen || m.detail.ICCID != m.profiles[1].ICCID || m.busy != "" {
		t.Fatalf("wrong profile after detail requests: %+v", m.detail)
	}
}
