package tui

import (
	"context"
	"errors"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
)

type foregroundOperation string

const (
	discoveringDevices   foregroundOperation = "Finding devices…"
	openingCard          foregroundOperation = "Reading card…"
	checkingSlots        foregroundOperation = "Checking modem slots…"
	readingProfile       foregroundOperation = "Reading profile…"
	applyingChange       foregroundOperation = "Applying change…"
	readingNotifications foregroundOperation = "Reading notifications…"
	sendingNotifications foregroundOperation = "Sending notifications…"
	readingCardInfo      foregroundOperation = "Reading card information…"
)

// Background commands produce data. Only the event loop applies it to the model.
type foregroundData interface {
	apply(*model, error) tea.Cmd
}

type foregroundReply struct {
	id   uint64
	data foregroundData
	err  error
}

func startCommand[T foregroundData](m *model, operation foregroundOperation, work func(context.Context, *connection) (T, error)) tea.Cmd {
	m.busy = operation
	m.commandID++
	id, ctx, conn := m.commandID, m.ctx, m.conn
	return func() tea.Msg {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		var empty T
		if err := ctx.Err(); err != nil {
			return foregroundReply{id: id, data: empty, err: err}
		}
		if conn.closed {
			return foregroundReply{id: id, data: empty, err: errors.New("session closed")}
		}
		data, err := work(ctx, conn)
		return foregroundReply{id: id, data: data, err: err}
	}
}

type devicesDiscovered []app.Device

func (devices devicesDiscovered) apply(m *model, err error) tea.Cmd {
	m.devices, m.cursor, m.screen = devices, 0, devicesScreen
	m.devicePreviews = make(map[app.Target]devicePreview)
	auto := m.firstScan && err == nil && len(devices) == 1
	m.firstScan = false
	if auto {
		return m.choose(devices[0])
	}
	return m.nextPreview()
}

type slotsRead []int

func (slots slotsRead) apply(m *model, err error) tea.Cmd {
	m.slots = slots
	if err != nil {
		m.slots = []int{1, 2, 3, 4, 5}
	}
	switch len(m.slots) {
	case 0:
		m.screen = devicesScreen
		m.notice = "No selectable SIM slots on " + m.target.DisplayName() + "."
	case 1:
		return m.open(m.slots[0])
	default:
		m.screen, m.input = slotScreen, strconv.Itoa(m.slots[0])
	}
	return m.nextPreview()
}

type profileSnapshot struct {
	profiles    []app.Profile
	freeStorage *uint64
}

func (s profileSnapshot) show(m *model, err error) {
	m.screen, m.stale = profilesScreen, err != nil
	m.profiles, m.freeStorage, m.cursor = s.profiles, s.freeStorage, 0
	for i, p := range m.visible() {
		if p.ICCID == m.detail.ICCID {
			m.cursor = i
			break
		}
	}
}

type cardOpened struct {
	eid      string
	snapshot profileSnapshot
}

func (r cardOpened) apply(m *model, err error) tea.Cmd {
	m.eid = r.eid
	r.snapshot.show(m, err)
	return nil
}

type profileChanged struct {
	port     *byte
	snapshot profileSnapshot
	writeErr error
}

func (r profileChanged) apply(m *model, readErr error) tea.Cmd {
	if readErr != nil {
		m.notice = "Profile status unverified. Press r to reconnect. " + errors.Join(r.writeErr, readErr).Error()
	} else {
		m.filter = ""
		if r.writeErr != nil {
			m.notice = r.writeErr.Error()
		} else {
			m.notice = "Change applied."
			if r.port != nil {
				m.notice = "Change applied on eSIM port " + strconv.Itoa(int(*r.port)) + "."
			}
		}
	}
	r.snapshot.show(m, readErr)
	return nil
}

type notificationsRead struct {
	entries []app.Notification
	sent    bool
}

func (r notificationsRead) apply(m *model, err error) tea.Cmd {
	m.notifications = r.entries
	m.notificationCursor = min(m.notificationCursor, max(0, len(r.entries)-1))
	if r.sent && err == nil {
		m.notice = "Notifications sent."
	}
	return nil
}

type cardInfoRead app.CardInfo

func (info cardInfoRead) apply(m *model, _ error) tea.Cmd {
	if len(info.ReadErrors) > 0 && m.notice == strings.Join(info.ReadErrors, "\n") {
		m.notice = "" // These diagnostics are displayed with the card fields.
	}
	m.infoLayout = infoLayout{}
	m.cardInfo, m.infoOffset = app.CardInfo(info), 0
	m.freeStorage = nil
	if info.CardPlatform != nil {
		m.freeStorage = &info.FreeNonVolatileBytes
	}
	return nil
}

type profileRead app.Profile

func (profile profileRead) apply(m *model, err error) tea.Cmd {
	m.infoLayout = infoLayout{}
	if err == nil {
		m.screen, m.detail, m.infoOffset = detailScreen, app.Profile(profile), 0
	}
	return nil
}
