package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

type installPage uint8

const (
	activationPage installPage = iota
	serverPage
	identityPage
	progressPage
	consentPage
	codePage
	eventsPage
	outcomePage
	matchingPage
	recoveryPage
	transferByICCIDPage
	destinationEIDPage
	destinationTACPage
)

type installFlow struct {
	pollICCID                                                   string
	transferICCID, destinationEID, destinationTAC, transferCode string
	discovery                                                   bool
	rpm                                                         bool
	recoveryICCID                                               string
	consentOffset                                               int
	page                                                        installPage
	input, activation, server, status                           string
	form                                                        downloadForm
	stage                                                       lpa.DownloadStage
	host                                                        string
	device                                                      lpa.DeviceInfo
	events                                                      []sgp22.EventEntry
	cursor                                                      int
	job                                                         *installJob
	prompt                                                      installPrompt
	outcome                                                     app.InstallResult
	failure                                                     error
}

func (m *model) startInstall(discovery bool) tea.Cmd {
	m.install = &installFlow{page: activationPage, discovery: discovery}
	if discovery {
		m.install.page = serverPage
	}
	return nil
}

func (m *model) cancelInstall() {
	if m.install != nil && m.install.job != nil {
		m.install.job.cancel()
	}
}

func (m *model) installUpdate(msg tea.Msg) tea.Cmd {
	f := m.install
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case installPrompt:
		if f.job != msg.job || f.job.ctx.Err() != nil {
			return nil
		}
		f.consentOffset = 0
		f.prompt = msg
		f.page = msg.page
		f.status, f.input = msg.text, ""
		if msg.page == progressPage {
			f.stage = lpa.DownloadStage(msg.text)
			return f.job.listen
		}
	case installFinished:
		if f.job != msg.job {
			return nil
		}
		f.job.cancel()
		if msg.result.Installed {
			m.freeStorage = msg.freeStorage
		}
		f.job = nil
		f.consentOffset = 0
		if msg.transferCode != "" {
			f.transferCode = msg.transferCode
		}
		f.prompt = installPrompt{}
		f.input, f.status = "", ""
		if m.quitting {
			return tea.Quit
		}
		if msg.resend {
			if msg.err != nil {
				f.status = "Notification delivery failed: " + msg.err.Error()
			} else {
				f.status = "Notifications sent."
				if f.outcome.Installed {
					f.failure = nil // The only outstanding error was delivery of the receipt.
				}
				f.outcome.NotificationPending = false
			}
			f.page = outcomePage
		} else if msg.requestMatching {
			f.page = matchingPage
		} else if msg.entries != nil && msg.err == nil {
			f.events, f.cursor, f.page = msg.entries, 0, eventsPage
		} else {
			f.outcome, f.failure, f.page = msg.result, msg.err, outcomePage
		}
	case tea.PasteMsg:
		if f.page == activationPage {
			f.form.paste(msg.Content, &f.status)
		} else if f.editable() {
			f.input += clean(msg.Content)
		}
	case tea.KeyPressMsg:
		return m.installKey(msg)
	}
	return nil
}

func (f *installFlow) editable() bool {
	return f.page == destinationEIDPage || f.page == destinationTACPage || f.page == recoveryPage || f.page == transferByICCIDPage || f.page == activationPage || f.page == serverPage || f.page == identityPage || f.page == codePage || f.page == matchingPage
}

func (m *model) installKey(key tea.KeyPressMsg) tea.Cmd {
	f := m.install
	k := key.String()
	if k == "ctrl+c" || (k == "q" && !f.editable()) {
		m.quitting = true
		m.cancel()
		if f.job == nil {
			return tea.Quit
		}
		f.page, f.status = progressPage, "Finishing current operation…"
		return nil
	}
	if k == "esc" {
		if f.job == nil {
			return m.leaveInstall()
		}
		m.cancelInstall()
		f.page, f.input, f.status = progressPage, "", "Cancellation requested…"
		return nil
	}
	if f.job != nil && f.job.ctx.Err() != nil {
		return nil
	}
	if f.page == activationPage {
		fields := downloadFieldCount
		if f.rpm {
			fields = confirmationField
		}
		switch k {
		case "tab", "down":
			f.form.focus = (f.form.focus + 1) % fields
		case "shift+tab", "up":
			f.form.focus = (f.form.focus + fields - 1) % fields
		case "enter":
			return m.installSubmit()
		default:
			f.form.setCurrent(editText(*f.form.current(), key))
		}
		return nil
	}
	if f.page == identityPage && k == "f2" && m.target.MEP == iso7816.SEP {
		if f.device.Capabilities.V3.FormFactor == 0 {
			f.device.Capabilities.V3.FormFactor = 1
		} else {
			f.device.Capabilities.V3.FormFactor = 0
		}
		return nil
	}
	if f.editable() {
		if k == "enter" {
			return m.installSubmit()
		}
		f.input = editText(f.input, key)
		return nil
	}
	switch f.page {
	case consentPage:
		switch k {
		case "up":
			f.consentOffset = max(0, f.consentOffset-1)
		case "down":
			_, width, height, _, _ := m.frame()
			f.consentOffset = min(f.consentOffset+1, max(0, len(m.consentLines(width))-height))
		}
		if k == "y" {
			return f.answer(installAnswer{})
		}
		if k == "n" {
			return f.answer(installAnswer{err: lpa.ErrRejected})
		}
	case eventsPage:
		switch k {
		case "up":
			f.cursor = max(0, f.cursor-1)
		case "down":
			f.cursor = min(max(0, len(f.events)-1), f.cursor+1)
		case "enter":
			if len(f.events) > 0 {
				return m.runInstall(f.events[f.cursor])
			}
		}
	case outcomePage:
		if k == "up" || k == "down" {
			_, w, h, _, _ := m.frame()
			if k == "up" {
				f.consentOffset = max(0, f.consentOffset-1)
			} else {
				f.consentOffset = min(max(0, len(m.outcomeLines(w))-h), f.consentOffset+1)
			}
			return nil
		}
		if k == "enter" {
			return m.leaveInstall()
		}
		if k == "s" && f.outcome.NotificationPending {
			return m.resendInstallNotification()
		}
	}
	return nil
}

func (m *model) leaveInstall() tea.Cmd {
	refresh := m.install.outcome.Installed || m.install.rpm || len(m.install.outcome.RPM) != 0 || m.install.transferICCID != ""
	m.install = nil
	if refresh {
		return m.open(m.target.Slot)
	}
	return nil
}

func (m *model) installSubmit() tea.Cmd {
	f := m.install
	switch f.page {
	case activationPage:
		if !f.form.submit(f, m.version) {
			return nil
		}
	case matchingPage:
		f.form.matching = strings.TrimSpace(f.input)
		if f.form.matching == "" {
			f.status = "Enter the activation code supplied by your operator."
			return nil
		}
		ac, err := f.form.activationCode(m.version)
		if err != nil {
			f.status = err.Error()
			return nil
		}
		f.activation = ac
		return m.runInstall(sgp22.EventEntry{})
	case destinationEIDPage:
		if f.input != "" && (len(f.input) != 32 || strings.Trim(f.input, "0123456789") != "") {
			f.status = "Enter a 32-digit EID or leave blank."
			return nil
		}
		f.destinationEID, f.input, f.status, f.page = f.input, "", "", destinationTACPage
		return nil
	case destinationTACPage:
		if f.input != "" && (len(f.input) != 8 || strings.Trim(f.input, "0123456789") != "") {
			f.status = "Enter an 8-digit TAC or leave blank."
			return nil
		}
		f.destinationTAC = f.input
	case recoveryPage, transferByICCIDPage:
		if (len(f.input) != 19 && len(f.input) != 20) || strings.Trim(f.input, "0123456789") != "" {
			f.status = "Enter the deleted profile’s full ICCID."
			return nil
		}
		if f.page == transferByICCIDPage {
			f.transferICCID, f.input, f.status, f.page = f.input, "", "", destinationEIDPage
			return nil
		}
		f.recoveryICCID = f.input
	case serverPage:
		f.server = strings.TrimSpace(f.input)
	case identityPage:
		device, err := app.ParseDeviceInfo(f.input, m.version)
		if err != nil {
			f.status = err.Error()
			return nil
		}
		device.Capabilities.V3.FormFactor = f.device.Capabilities.V3.FormFactor
		f.device = device
		return m.runInstall(sgp22.EventEntry{})
	case codePage:
		if f.input == "" {
			f.status = "Enter the operator confirmation code."
			return nil
		}
		return f.answer(installAnswer{code: f.input})
	}
	f.page, f.input, f.status = identityPage, "", ""
	return nil
}

func (f *installFlow) answer(a installAnswer) tea.Cmd {
	f.prompt.reply <- a
	f.prompt = installPrompt{}
	f.page, f.input, f.status = progressPage, "", "Continuing…"
	return f.job.listen
}
