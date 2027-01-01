package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

type localCard struct {
	*testCard
	queue   []app.Notification
	sendErr error
	sends   int
}

func (c *localCard) Delete(ctx context.Context, id string) error {
	c.writes++
	c.rows = slices.DeleteFunc(c.rows, func(p app.Profile) bool {
		return p.ICCID == id
	})
	return nil
}
func (c *localCard) Notifications(context.Context) ([]app.Notification, error) {
	return slices.Clone(c.queue), nil
}
func (c *localCard) SendNotifications(context.Context) error {
	c.sends++
	c.queue = c.queue[1:]
	return c.sendErr
}
func (c *localCard) CardInfo(ctx context.Context) (app.CardInfo, error) {
	id, err := c.EID(ctx)
	return app.CardInfo{EID: id, CardPlatform: &app.CardPlatform{FirmwareVersion: "1.2.3", FreeNonVolatileBytes: 8192}}, err
}

func TestDeleteNeedsDisabledProfileAndConsent(t *testing.T) {
	m, c := setup(t)
	m.conn.card = &localCard{testCard: c}
	drain(m, press(m, tea.KeyEnter))
	drain(m, typeText(m, "x"))
	if m.screen != detailScreen {
		t.Fatal("enabled profile offered for deletion")
	}
	drain(m, press(m, tea.KeyEscape))
	drain(m, press(m, tea.KeyDown))
	drain(m, press(m, tea.KeyEnter))
	drain(m, typeText(m, "x"))
	if !strings.Contains(m.View().Content, c.rows[1].ICCID) || !strings.Contains(m.View().Content, "Permanently delete") {
		t.Fatal(m.View().Content)
	}
	drain(m, press(m, tea.KeyEscape))
	if c.writes != 0 {
		t.Fatal("delete ran on cancel")
	}
	drain(m, typeText(m, "x"))
	drain(m, typeText(m, "y"))
	if c.writes != 0 {
		t.Fatal("first confirmation deleted the profile")
	}
	drain(m, typeText(m, "y"))
	if c.writes != 1 || len(m.profiles) != 1 || m.profiles[0].Name != "Home" {
		t.Fatalf("writes %d, profiles %+v", c.writes, m.profiles)
	}
}

func TestPartialNotificationSend(t *testing.T) {
	m, c := setup(t)
	card := &localCard{testCard: c, queue: []app.Notification{
		{Sequence: 3, Operation: "install", Address: "one.example"},
		{Sequence: 4, Operation: "enable", Address: "two.example"},
	}, sendErr: errors.New("recipient offline")}
	m.conn.card = card
	drain(m, typeText(m, "n"))
	drain(m, press(m, tea.KeyDown))
	pending := typeText(m, "s")
	if typeText(m, "s") != nil {
		t.Fatal("duplicate send")
	}
	drain(m, pending)
	if card.sends != 1 || len(m.notifications) != 1 || m.notificationCursor != 0 || !strings.Contains(m.View().Content, "two.example") || !strings.Contains(m.notice, "offline") {
		t.Fatal(m.View().Content)
	}
	drain(m, typeText(m, "r"))
	if card.sends != 1 {
		t.Fatal("refresh resent notifications")
	}
	card.sendErr = nil
	drain(m, typeText(m, "s"))
	if len(m.notifications) != 0 || card.sends != 2 {
		t.Fatal(m.View().Content)
	}
	drain(m, press(m, tea.KeyEscape))
	if m.screen != profilesScreen {
		t.Fatal(m.View().Content)
	}
}

func TestCanceledNotificationSendReportsCauseOnce(t *testing.T) {
	m, _ := setup(t)
	card := &waitingNotificationCard{started: make(chan struct{})}
	m.conn.card = card
	go func() {
		<-card.started
		m.cancel()
	}()
	reply := m.loadNotifications(true)().(foregroundReply)
	if !errors.Is(reply.err, context.Canceled) || reply.err.Error() != context.Canceled.Error() {
		t.Fatalf("send notifications error = %v, want one cancellation", reply.err)
	}
}

func TestCardInfoIncludesFullEID(t *testing.T) {
	m, c := setup(t)
	m.conn.card = &localCard{testCard: c}
	drain(m, typeText(m, "i"))
	view := m.View().Content
	id, _ := c.EID(t.Context())
	for _, field := range []string{id, "1.2.3", "8 KiB"} {
		if !strings.Contains(view, field) {
			t.Errorf("missing %q: %s", field, view)
		}
	}
	drain(m, press(m, tea.KeyEscape))
	if m.screen != profilesScreen {
		t.Fatal(m.View().Content)
	}
}
