package tui

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
)

type screen uint8

const (
	devicesScreen screen = iota
	driverScreen
	pathScreen
	slotScreen
	portScreen
	profilesScreen
	filterScreen
	detailScreen
	confirmScreen
	renameScreen
	notificationsScreen
	cardInfoScreen
)

type model struct {
	ctx      context.Context
	cancel   context.CancelFunc
	conn     *connection
	version  lpa.Version
	quitting bool

	screen          screen
	theme           *palette
	width, height   int
	cursor          int
	input           string
	notice          string
	busy            foregroundOperation
	commandID       uint64
	action          profileAction
	confirmFrom     screen
	confirmOffset   int
	actionsOpen     bool
	actionCursor    int
	deleteConfirmed bool

	devices        []app.Device
	target         app.Target
	firstScan      bool
	slots          []int
	devicePreviews map[app.Target]devicePreview
	deviceProbe    previewRequest

	profiles    []app.Profile
	detail      app.Profile
	filter      string
	filtered    []app.Profile
	stale       bool
	inspector   profileInspector
	install     *installFlow
	eid         string
	freeStorage *uint64
	cardInfo    app.CardInfo
	infoLayout  infoLayout
	infoOffset  int

	notifications      []app.Notification
	notificationCursor int
}

func newModel(parent context.Context, b app.Backend) *model {
	ctx, cancel := context.WithCancel(parent)
	return &model{
		ctx: ctx, cancel: cancel, conn: &connection{backend: b},
		theme:     initialTheme(),
		firstScan: true, busy: discoveringDevices, width: 80, height: 24,
	}
}

// Run uses the selected RSP version for all card sessions.
func Run(ctx context.Context, b app.Backend, input io.Reader, output io.Writer, version lpa.Version) error {
	m := newModel(ctx, b)
	m.version = version
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(input), tea.WithOutput(output)).Run()
	m.cancel()
	return errors.Join(err, m.conn.shutdown())
}

func (m *model) Init() tea.Cmd { return m.scanDevices() }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Bubble Tea reports the color profile at startup. Query the background
	// independently of device discovery, including while a form is open.
	switch msg := msg.(type) {
	case tea.ColorProfileMsg:
		if m.theme != nil {
			return m, tea.RequestBackgroundColor
		}
		return m, nil
	case tea.BackgroundColorMsg:
		if m.theme != nil && msg.Color != nil {
			m.theme = darkTheme
			if !msg.IsDark() {
				m.theme = lightTheme
			}
			m.infoLayout = infoLayout{}
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, m.syncInspector()
	case inspectorReply:
		// A preview can finish during a foreground command or an install.
		m.inspector.receive(msg)
		return m, m.syncInspector()
	}
	cmd := m.update(msg)
	if cmd == nil {
		cmd = m.syncInspector()
	}
	return m, cmd
}

func (m *model) update(msg tea.Msg) tea.Cmd {
	if m.install != nil {
		return m.installUpdate(msg)
	}
	switch msg := msg.(type) {
	case previewResult:
		if !m.deviceProbe.finish(msg.epoch) {
			return nil
		}
		m.devicePreviews[msg.target] = msg.preview
		return m.nextPreview()
	case foregroundReply:
		if msg.id != m.commandID || m.busy == "" {
			return nil
		}
		m.busy = ""
		if m.quitting {
			return tea.Quit
		}
		m.notice = ""
		if msg.err != nil {
			m.notice = msg.err.Error()
		}
		return msg.data.apply(m, msg.err)
	case tea.PasteMsg:
		if m.editing() && m.busy == "" && !m.quitting {
			m.input += clean(msg.Content)
			return m.nextPreview()
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return nil
}

func (m *model) discover() tea.Cmd {
	m.inspector.reset()
	m.deviceProbe.stop()
	m.freeStorage = nil
	m.target, m.eid = app.Target{}, ""
	m.profiles, m.detail = nil, app.Profile{}
	m.setFilter("")
	m.notice, m.screen = "", devicesScreen
	return m.scanDevices()
}

func (m *model) choose(d app.Device) tea.Cmd {
	m.target = app.Target{Device: d}
	m.slots = nil
	m.freeStorage = nil
	m.detail, m.eid = app.Profile{}, ""
	m.setFilter("")
	if d.Driver == app.DriverQMI {
		m.deviceProbe.stop()
		m.screen = devicesScreen
		return m.readSlots(d)
	}
	return m.open(0)
}

func (m *model) open(slot int) tea.Cmd {
	m.inspector.reset()
	t, err := m.target.WithSlot(slot)
	if err != nil {
		m.notice = err.Error()
		return nil
	}
	m.deviceProbe.stop()
	t.Version = m.version
	m.target, m.screen, m.notice = t, profilesScreen, ""
	return m.openCard(t)
}

// Committed filters only change when the query or the card snapshot changes.
// The editor uses matchingProfiles separately to preview an uncommitted query.
func (m *model) setFilter(query string) {
	m.filter, m.filtered = query, nil
	if query != "" {
		m.filtered = m.matchingProfiles(query)
	}
}

func (m *model) visible() []app.Profile {
	if m.filter != "" {
		return m.filtered
	}
	return m.profiles
}

func (m *model) selectedProfile() (app.Profile, bool) {
	rows := m.visible()
	if m.cursor < 0 || m.cursor >= len(rows) {
		return app.Profile{}, false
	}
	return rows[m.cursor], true
}

func (m *model) selectICCID(id string) {
	m.cursor = 0
	if id != "" {
		for i, p := range m.visible() {
			if p.ICCID == id {
				m.cursor = i
				break
			}
		}
	}
}

func (m *model) matchingProfiles(query string) []app.Profile {
	if query == "" {
		return m.profiles
	}
	filter := strings.ToLower(query)
	out := make([]app.Profile, 0, len(m.profiles))
	for _, p := range m.profiles {
		for _, field := range []string{p.ICCID, p.Name, p.Nickname, p.Provider, p.State.String()} {
			if strings.Contains(strings.ToLower(field), filter) {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func (m *model) inputSlot() (int, bool) {
	slot, err := strconv.Atoi(m.input)
	return slot, err == nil && slices.Contains(m.slots, slot)
}

func (m *model) editing() bool {
	return m.screen == filterScreen || m.screen == renameScreen || m.screen == pathScreen || m.screen == slotScreen || m.screen == portScreen
}

func (m *model) key(key tea.KeyPressMsg) tea.Cmd {
	code := shortcutCode(key, 0)
	if shortcutCode(key, tea.ModCtrl) == 'c' || (code == 'q' && (!m.editing() || m.busy != "")) {
		m.quitting = true
		m.cancel()
		if m.busy == "" {
			return tea.Quit
		}
		return nil
	}
	if m.busy != "" || m.quitting {
		return nil
	}
	if m.actionsOpen {
		return m.actionsKey(code)
	}
	if m.editing() {
		return m.edit(key)
	}
	if scrollKey(code) {
		m.scroll(code)
		return nil
	}
	switch m.screen {
	case devicesScreen:
		return m.actionsKey(code)
	case profilesScreen:
		if code == tea.KeyEsc && m.filter != "" {
			p, _ := m.selectedProfile()
			m.setFilter("")
			m.selectICCID(p.ICCID)
			return nil
		}
		return m.actionsKey(code)
	case driverScreen:
		switch code {
		case '1', '2':
			driver := app.DriverCCID
			if code == '2' {
				driver = app.DriverQMI
			}
			m.target = app.Target{Device: app.Device{Driver: driver}}
			m.screen, m.input = pathScreen, ""
		case tea.KeyEsc:
			m.screen = devicesScreen
			return m.nextPreview()
		}
	case notificationsScreen:
		switch code {
		case tea.KeyEsc, tea.KeyLeft:
			m.screen, m.notice = profilesScreen, ""
		case 'r':
			return m.showNotifications()
		case 's':
			if len(m.notifications) > 0 {
				return m.loadNotifications(true)
			}
		}
	case cardInfoScreen:
		switch code {
		case tea.KeyEsc, tea.KeyLeft:
			m.screen, m.notice = profilesScreen, ""
		case 'r':
			return m.showCardInfo()
		}
	case detailScreen:
		if code == tea.KeyEsc || code == tea.KeyLeft {
			m.screen = profilesScreen
			return nil
		}
		return m.actionsKey(code)
	case confirmScreen:
		switch code {
		case tea.KeyEsc, 'n':
			m.screen = m.confirmFrom
		case 'y':
			if m.action == deleteAction && !m.deleteConfirmed {
				m.deleteConfirmed = true
				m.confirmOffset = 0
				return nil
			}
			return m.write(m.action, "")
		}
	}
	return nil
}

func (m *model) scroll(code rune) {
	switch m.screen {
	case devicesScreen:
		m.cursor = moveCursor(code, m.cursor, len(m.devices))
	case profilesScreen:
		if code == tea.KeyPgUp || code == tea.KeyPgDown {
			m.pageInspector(code)
		} else {
			m.cursor = moveCursor(code, m.cursor, len(m.visible()))
		}
	case notificationsScreen:
		m.notificationCursor = moveCursor(code, m.notificationCursor, len(m.notifications))
	case detailScreen, cardInfoScreen:
		frame := m.frame()
		m.infoOffset = scrollOffset(code, len(m.infoPage(frame.width).lines), frame.height, m.infoOffset)
	case confirmScreen:
		frame := m.frame()
		lines := m.profileConfirmation(frame.width, frame.height)
		m.confirmOffset = scrollOffset(code, len(lines), frame.height, m.confirmOffset)
	}
}

func moveCursor(code rune, cursor, count int) int {
	switch code {
	case tea.KeyUp:
		return max(0, cursor-1)
	case tea.KeyDown:
		return min(max(0, count-1), cursor+1)
	}
	return cursor
}

func (m *model) write(action profileAction, name string) tea.Cmd {
	m.inspector.reset()
	m.notice = ""
	return m.mutate(action, m.detail.ICCID, name)
}

func (m *model) edit(key tea.KeyPressMsg) tea.Cmd {
	switch shortcutCode(key, 0) {
	case tea.KeyEsc:
		switch m.screen {
		case filterScreen, portScreen:
			m.screen = profilesScreen
		case renameScreen:
			m.screen = detailScreen
		default:
			m.screen = devicesScreen
		}
		m.notice = ""
	case tea.KeyEnter:
		switch m.screen {
		case filterScreen:
			m.setFilter(m.input)
			m.screen, m.cursor = profilesScreen, 0
		case renameScreen:
			return m.write(renameAction, m.input)
		case slotScreen:
			n, ok := m.inputSlot()
			if !ok {
				m.notice = "Choose one of the listed QMI slots."
				return nil
			}
			return m.open(n)
		case portScreen:
			parts := strings.Fields(strings.ToLower(m.input))
			if len(parts) == 0 || len(parts) > 2 {
				m.notice = "Enter a mode and optional port."
				return nil
			}
			mode, err := iso7816.ParseMEPMode(parts[0])
			if err != nil {
				m.notice = err.Error()
				return nil
			}
			port := -1
			if len(parts) == 2 {
				n, err := strconv.Atoi(parts[1])
				if err != nil || n < 0 {
					m.notice = "Enter a nonnegative port number."
					return nil
				}
				port = n
			}
			t, err := m.target.WithPort(mode, port)
			if err != nil {
				m.notice = err.Error()
				return nil
			}
			m.target = t
			return m.open(t.Slot)
		case pathScreen:
			if m.input == "" {
				m.notice = "Enter a device name or path."
				return nil
			}
			for _, device := range m.devices {
				if device.Driver == m.target.Driver && device.Device == m.input {
					return m.choose(device)
				}
			}
			return m.choose(app.Device{Driver: m.target.Driver, Device: m.input})
		}
	default:
		m.input = editText(m.input, key)
	}
	return m.nextPreview()
}

func shortcutCode(key tea.KeyPressMsg, modifiers tea.KeyMod) rune {
	if key.Text != "" && key.Text != " " {
		code, size := utf8.DecodeRuneInString(key.Text)
		if modifiers == 0 && size == len(key.Text) {
			return code
		}
		return 0
	}
	if key.Mod&^(tea.ModCapsLock|tea.ModNumLock|tea.ModScrollLock) != modifiers {
		return 0
	}
	if key.BaseCode != 0 && key.Code > unicode.MaxASCII && key.Code <= unicode.MaxRune {
		return key.BaseCode
	}
	return key.Code
}

func editText(value string, key tea.KeyPressMsg) string {
	switch {
	case shortcutCode(key, tea.ModCtrl) == 'u':
		return ""
	case shortcutCode(key, 0) == tea.KeyBackspace:
		_, size := utf8.DecodeLastRuneInString(value)
		return value[:len(value)-size]
	default:
		return value + clean(key.Text)
	}
}
