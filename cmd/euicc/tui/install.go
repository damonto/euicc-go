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
	offset        int
	job           *installJob
	prompt        installPrompt
	profile       app.Profile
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
	case installPrompt:
		if f.job == nil || f.job != msg.job || f.job.ctx.Err() != nil {
			return nil
		}
		f.offset = 0
		if msg.page == consentPage && (msg.name != "" || msg.iccid != "") {
			// Keep the profile identity after the prompt and reply channel are released.
			f.profile = app.Profile{Name: msg.name, Provider: msg.provider, ICCID: msg.iccid}
		}
		f.prompt = msg
		f.page = msg.page
		f.status, f.input = msg.text, ""
		if msg.page == progressPage {
			f.stage = msg.stage
			return f.job.listen
		}
	case installFinished:
		if f.job == nil || f.job != msg.job {
			return nil
		}
		f.finish(msg)
		if msg.outcome.Installed {
			m.freeStorage = msg.freeStorage
		}
		if m.quitting {
			return tea.Quit
		}
	case tea.PasteMsg:
		if f.page == activationPage {
			f.status = ""
			if err := f.form.paste(msg.Content); err != nil {
				f.status = err.Error()
			}
		} else if f.editable() {
			f.input += clean(msg.Content)
			f.status = ""
		}
	case tea.KeyPressMsg:
		return m.installKey(msg)
	}
	return nil
}

func (f *installFlow) finish(msg installFinished) {
	f.job.cancel()
	f.job = nil
	f.prompt = installPrompt{}
	f.input, f.status, f.offset = "", "", 0
	if msg.requestMatching {
		// Only this retry needs the original order and any prefilled code.
		f.page = matchingPage
		return
	}
	f.form = downloadForm{}
	f.page = outcomePage
	if msg.operation == resendOperation {
		if msg.err != nil {
			f.status = "Notification delivery failed: " + msg.err.Error()
		} else {
			f.status = "Notifications sent."
			if pending := f.pendingNotification(); pending != nil {
				f.failure = pending.WithoutNotification()
			}
		}
		return
	}

	f.outcome, f.failure, f.transferCode = msg.outcome, msg.err, msg.transferCode
	if r := msg.outcome.Installation; msg.outcome.Installed && r != nil && r.Notification != nil && len(r.Notification.ICCID) > 0 {
		f.profile.ICCID = r.Notification.ICCID.String()
	}
	if msg.err == nil && (msg.operation == discoveryOperation || msg.outcome.Events != nil) {
		f.cursor, f.page = 0, eventsPage
		return
	}
	// The outcome and notification retry don't need the device or credentials.
	f.installRequest = installRequest{operation: f.operation}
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
	if f.operation == downloadOperation && code == tea.KeyF3 {
		switch f.page {
		case activationPage:
			// Never send credentials from the form to the card's default server.
			f.form = downloadForm{}
			f.host, f.activation, f.page, f.status = "", nil, identityPage, ""
			return nil
		case identityPage:
			f.host, f.activation, f.page, f.status = "", nil, activationPage, ""
			return nil
		}
	}
	if f.page == activationPage && code != tea.KeyEnter {
		f.editActivation(key)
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
		if value := editText(f.input, key); value != f.input {
			f.input, f.status = value, ""
		}
		return nil
	}
	if (f.page == consentPage || f.page == outcomePage) && scrollKey(code) {
		frame := m.frame()
		layout := f.layout(frame.width, frame.height)
		f.offset = scrollOffset(code, len(m.installText(layout.width)), layout.height, f.offset)
		return nil
	}
	switch f.page {
	case consentPage:
		switch code {
		case 'y':
			return f.answer(installAnswer{})
		case 'n':
			return f.answer(installAnswer{err: lpa.ErrRejected})
		}
	case eventsPage:
		switch code {
		case tea.KeyUp, tea.KeyDown:
			f.cursor = moveCursor(code, f.cursor, len(f.outcome.Events))
		case tea.KeyEnter:
			if len(f.outcome.Events) > 0 {
				f.operation, f.event = eventOperation, f.outcome.Events[f.cursor]
				f.host = f.event.Address
				return m.runInstall()
			}
		}
	case outcomePage:
		switch code {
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
	if f.outcome.Installed {
		m.setFilter("")
		m.detail = app.Profile{ICCID: f.profile.ICCID}
	}
	if refresh {
		return m.open(m.target.Slot)
	}
	return nil
}

func (m *model) installSubmit() tea.Cmd {
	f := m.install
	switch f.page {
	case activationPage:
		ac, err := f.form.submit(m.version, f.operation == rpmOperation)
		if err != nil {
			f.status = err.Error()
			return nil
		}
		f.activation, f.host = ac, ""
		if ac != nil {
			// The parsed host can share backing storage with the full LPA code.
			f.host = strings.Clone(ac.SMDP.Host)
		}
		f.page, f.status = identityPage, ""
		return nil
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
