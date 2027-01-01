package tui

import (
	"context"
	"errors"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

// connection owns the session used by background commands. Shutdown can be
// requested by the terminal while a command is still in flight.
type connection struct {
	backend app.Backend
	mu      sync.Mutex
	card    app.Session
	closed  bool
}

func (c *connection) disconnect() error {
	if c.card == nil {
		return nil
	}
	err := c.card.Close()
	c.card = nil
	return err
}

func (c *connection) shutdown() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return c.disconnect()
}

func (m *model) scanDevices() tea.Cmd {
	return startCommand(m, discoveringDevices, func(ctx context.Context, c *connection) (devicesDiscovered, error) {
		closeErr := c.disconnect()
		devices, err := c.backend.Discover(ctx)
		return devices, errors.Join(closeErr, err)
	})
}

// Some backends cannot report the physical slot topology. Keep manual selection
// available for them, and for modems whose slot-status request fails.
func (m *model) readSlots(d app.Device) tea.Cmd {
	return startCommand(m, checkingSlots, func(ctx context.Context, c *connection) (slotsRead, error) {
		reader, ok := c.backend.(interface {
			SelectableSlots(context.Context, app.Device) ([]int, error)
		})
		if !ok {
			return nil, errors.New("slot status unavailable")
		}
		return reader.SelectableSlots(ctx, d)
	})
}

func (m *model) openCard(target app.Target) tea.Cmd {
	return startCommand(m, openingCard, func(ctx context.Context, c *connection) (cardOpened, error) {
		// REFRESH may invalidate the old channel, including its close response.
		closeErr := c.disconnect()
		card, err := c.backend.Open(ctx, target)
		if err != nil {
			return cardOpened{}, errors.Join(closeErr, err)
		}
		c.card = card
		eid, err := card.EID(ctx)
		if err != nil {
			return cardOpened{}, errors.Join(err, c.disconnect())
		}
		snapshot, err := c.refreshProfiles(ctx)
		return cardOpened{eid: eid, snapshot: snapshot}, err
	})
}

func (m *model) readProfile(id string) tea.Cmd {
	return startCommand(m, readingProfile, func(ctx context.Context, c *connection) (profileRead, error) {
		p, err := c.card.Profile(ctx, id)
		return profileRead(p), err
	})
}

func (m *model) mutate(action profileAction, id, name string) tea.Cmd {
	return startCommand(m, applyingChange, func(ctx context.Context, c *connection) (profileChanged, error) {
		var err error
		var port *byte
		switch action {
		case enableAction, disableAction:
			port, err = c.card.Switch(ctx, id, action == enableAction)
		case deleteAction:
			err = c.card.Delete(ctx, id)
		case renameAction:
			err = c.card.Rename(ctx, id, name)
		default:
			return profileChanged{}, errors.New("unknown operation")
		}
		// A lost response may follow a successful change. Read the card again
		// before offering another operation, without resubmitting the change.
		snapshot, readErr := c.refreshProfiles(ctx)
		return profileChanged{snapshot: snapshot, writeErr: err, port: port}, readErr
	})
}

func (m *model) showNotifications() tea.Cmd {
	if m.screen != notificationsScreen {
		m.notificationCursor, m.notifications = 0, nil
	}
	m.screen = notificationsScreen
	return m.loadNotifications(false)
}

func (m *model) loadNotifications(send bool) tea.Cmd {
	m.notice = ""
	operation := readingNotifications
	if send {
		operation = sendingNotifications
	}
	return startCommand(m, operation, func(ctx context.Context, c *connection) (notificationsRead, error) {
		var sendErr error
		if send {
			sendErr = c.card.SendNotifications(ctx)
		}
		if err := ctx.Err(); err != nil {
			if errors.Is(sendErr, err) {
				return notificationsRead{}, sendErr
			}
			return notificationsRead{}, errors.Join(sendErr, err)
		}
		// A send may deliver some records before returning an error.
		entries, listErr := c.card.Notifications(ctx)
		return notificationsRead{entries: entries, sent: send}, errors.Join(sendErr, listErr)
	})
}

func (m *model) showCardInfo() tea.Cmd {
	m.screen, m.notice = cardInfoScreen, ""
	return startCommand(m, readingCardInfo, func(ctx context.Context, c *connection) (cardInfoRead, error) {
		info, err := c.card.CardInfo(ctx)
		return cardInfoRead(info), err
	})
}

// A failed storage query leaves profile management available. nil distinguishes
// an unavailable reading from a card reporting zero bytes free.
func (c *connection) refreshProfiles(ctx context.Context) (profileSnapshot, error) {
	profiles, err := c.card.Profiles(ctx)
	if err != nil {
		return profileSnapshot{}, errors.Join(err, c.disconnect())
	}
	return profileSnapshot{profiles: profiles, freeStorage: readFreeStorage(ctx, c.card)}, nil
}

func readFreeStorage(ctx context.Context, card app.Session) *uint64 {
	free, err := card.FreeStorageBytes(ctx)
	if err != nil {
		return nil
	}
	return &free
}
