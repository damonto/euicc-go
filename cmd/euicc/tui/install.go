package tui

import (
	"errors"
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
	installRequest
	page          installPage
	input, status string
	form          downloadForm
	stage         lpa.DownloadStage
	host          string
	cursor        int
	consentOffset int
	job           *installJob
	prompt        installPrompt
	outcome       lpa.ProfileResult
	transferCode  string
	failure       error
}

func (m *model) startInstall(operation installOperation, page installPage) tea.Cmd {
	m.install = &installFlow{installRequest: installRequest{operation: operation}, page: page}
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
			f.stage = msg.stage
			return f.job.listen
		}
	case installFinished:
		if f.job != msg.job {
			return nil
		}
		f.job.cancel()
		if msg.outcome.Installed {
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
		if msg.operation == resendOperation {
			if msg.err != nil {
				f.status = "Notification delivery failed: " + msg.err.Error()
			} else {
				f.status = "Notifications sent."
				if pending := f.pendingNotification(); pending != nil {
					f.failure = pending.WithoutNotification()
				}
			}
			f.page = outcomePage
		} else if msg.requestMatching {
			f.page = matchingPage
		} else {
			f.outcome, f.failure, f.page = msg.outcome, msg.err, outcomePage
			if msg.err == nil && (msg.operation == discoveryOperation || msg.outcome.Events != nil) {
				f.cursor, f.page = 0, eventsPage
			}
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
	switch f.page {
	case activationPage, serverPage, identityPage, codePage, matchingPage, recoveryPage, transferByICCIDPage, destinationEIDPage, destinationTACPage:
		return true
	}
	return false
}

func (f *installFlow) pendingNotification() *lpa.OperationError {
	var failure *lpa.OperationError
	if errors.As(f.failure, &failure) && failure.Notification != nil {
		return failure
	}
	return nil
}

func (m *model) installKey(key tea.KeyPressMsg) tea.Cmd {
	f := m.install
	code := shortcutCode(key, 0)
	if shortcutCode(key, tea.ModCtrl) == 'c' || (code == 'q' && !f.editable()) {
		m.quitting = true
		m.cancel()
		if f.job == nil {
			return tea.Quit
		}
		f.page, f.status = progressPage, "Finishing current operation…"
		return nil
	}
	if code == tea.KeyEsc {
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
		if f.operation == rpmOperation {
			fields = confirmationField
		}
		switch {
		case code == tea.KeyTab || code == tea.KeyDown:
			f.form.focus = (f.form.focus + 1) % fields
		case shortcutCode(key, tea.ModShift) == tea.KeyTab || code == tea.KeyUp:
			f.form.focus = (f.form.focus + fields - 1) % fields
		case code == tea.KeyEnter:
			return m.installSubmit()
		default:
			f.form.setCurrent(editText(*f.form.current(), key))
		}
		return nil
	}
	if f.page == identityPage && code == tea.KeyF2 && m.target.MEP == iso7816.SEP {
		if f.device.Capabilities.V3.FormFactor == sgp22.FormFactorRemovable {
			f.device.Capabilities.V3.FormFactor = sgp22.FormFactorFixed
		} else {
			f.device.Capabilities.V3.FormFactor = sgp22.FormFactorRemovable
		}
		return nil
	}
	if f.editable() {
		if code == tea.KeyEnter {
			return m.installSubmit()
		}
		f.input = editText(f.input, key)
		return nil
	}
	switch f.page {
	case consentPage:
		switch code {
		case tea.KeyUp:
			f.consentOffset = max(0, f.consentOffset-1)
		case tea.KeyDown:
			_, width, height, _, _ := m.frame()
			f.consentOffset = min(f.consentOffset+1, max(0, len(m.consentLines(width))-height))
		case 'y':
			return f.answer(installAnswer{})
		case 'n':
			return f.answer(installAnswer{err: lpa.ErrRejected})
		}
	case eventsPage:
		switch code {
		case tea.KeyUp:
			f.cursor = max(0, f.cursor-1)
		case tea.KeyDown:
			f.cursor = min(max(0, len(f.outcome.Events)-1), f.cursor+1)
		case tea.KeyEnter:
			if len(f.outcome.Events) > 0 {
				f.operation, f.event = eventOperation, f.outcome.Events[f.cursor]
				f.host = f.event.Address
				return m.runInstall()
			}
		}
	case outcomePage:
		switch code {
		case tea.KeyUp:
			f.consentOffset = max(0, f.consentOffset-1)
		case tea.KeyDown:
			_, w, h, _, _ := m.frame()
			f.consentOffset = min(max(0, len(m.outcomeLines(w))-h), f.consentOffset+1)
		case tea.KeyEnter:
			return m.leaveInstall()
		case 's':
			if f.pendingNotification() != nil {
				return m.startInstallJob(installRequest{operation: resendOperation})
			}
		}
	}
	return nil
}

func (m *model) leaveInstall() tea.Cmd {
	f := m.install
	refresh := f.outcome.Installed || len(f.outcome.RPM) != 0 || errors.Is(f.failure, lpa.ErrStateUncertain) ||
		f.page == outcomePage && (f.operation == rpmOperation || f.operation == pollOperation || f.operation == transferOperation)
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
		return m.runInstall()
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
		f.iccid = f.input
		if f.page == transferByICCIDPage {
			f.input, f.status, f.page = "", "", destinationEIDPage
			return nil
		}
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
		return m.runInstall()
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
