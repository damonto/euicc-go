package tui

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// The card command and terminal run independently. Prompt replies are buffered
// so a keypress never blocks the event loop if cancellation wins the race.
type installJob struct {
	ctx            context.Context
	cancel         context.CancelFunc
	updates        chan installPrompt
	consentReached bool // Written and checked on the download worker.
}

type installPrompt struct {
	job                            *installJob
	page                           installPage
	text, name, provider, iccid    string
	class, policy, providerMessage string
	reply                          chan installAnswer
}

type installAnswer struct {
	code string
	err  error
}

type installFinished struct {
	transferCode    string
	freeStorage     *uint64
	job             *installJob
	result          app.InstallResult
	entries         []sgp22v3.EventEntry
	resend          bool
	requestMatching bool
	err             error
}

func (j *installJob) listen() tea.Msg {
	select {
	case event := <-j.updates:
		return event
	case <-j.ctx.Done():
		return nil
	}
}

func (j *installJob) ask(ctx context.Context, p installPrompt) (string, error) {
	p.job = j
	p.reply = make(chan installAnswer, 1)
	select {
	case j.updates <- p:
	case <-ctx.Done():
		return "", ctx.Err()
	case <-j.ctx.Done():
		return "", j.ctx.Err()
	}
	select {
	case reply := <-p.reply:
		return reply.code, reply.err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-j.ctx.Done():
		return "", j.ctx.Err()
	}
}

func (j *installJob) options(device lpa.DeviceInfo, confirmation string) *lpa.DownloadOptions {
	return &lpa.DownloadOptions{
		Device: device,
		OnProgress: func(stage lpa.DownloadStage) {
			select {
			case j.updates <- installPrompt{job: j, page: progressPage, text: string(stage)}:
			case <-j.ctx.Done():
			}
		},
		Confirm: func(ctx context.Context, p *sgp22v3.ProfileInfo, strong bool) error {
			j.consentReached = true
			prompt := installPrompt{page: consentPage, name: p.ProfileName, provider: p.ServiceProviderName, iccid: p.ICCID.String()}
			prompt.class = p.ProfileClass.String()
			prompt.providerMessage = app.ProviderMessage(p.ServiceProviderMessage)
			var policies []string
			if p.ProfilePolicyRules.DisablingNotAllowed {
				policies = append(policies, "Disabling prohibited")
			}
			if p.ProfilePolicyRules.DeletionNotAllowed {
				policies = append(policies, "Deletion prohibited")
			}
			if p.ProfilePolicyRules.UpdateControl {
				policies = append(policies, "Update control")
			}
			prompt.policy = strings.Join(policies, ", ")
			_, err := j.ask(ctx, prompt)
			if err == nil && strong {
				prompt.text = "Confirm installation under the displayed policy?"
				_, err = j.ask(ctx, prompt)
			}
			return err
		},
		GetConfirmationCode: func(ctx context.Context) (string, error) {
			if confirmation != "" {
				return confirmation, nil
			}
			return j.ask(ctx, installPrompt{page: codePage})
		},
	}
}

func (j *installJob) confirmTransfer(ctx context.Context, profile *sgp22v3.ProfileInfo, message *sgp22v3.LocalisedTextMessage) error {
	p := installPrompt{page: consentPage, text: "Transfer " + clean(profile.ProfileName) + " to the new device?", providerMessage: app.ProviderMessage(message), provider: profile.ServiceProviderName, iccid: profile.ICCID.String()}
	if _, err := j.ask(ctx, p); err != nil {
		return err
	}
	p.text = "Confirm transfer, including disabling or deleting the source profile if required?"
	_, err := j.ask(ctx, p)
	return err
}

func (j *installJob) confirmRPM(ctx context.Context, commands []lpa.RPMCommand) error {
	var lines []string
	var strong bool
	for _, cmd := range commands {
		lines = append(lines, app.RPMCommandLabel(cmd))
		strong = strong || cmd.Strong
	}
	p := installPrompt{page: consentPage, text: "Execute remote profile commands?", policy: strings.Join(lines, ", ")}
	_, err := j.ask(ctx, p)
	if err == nil && strong {
		p.text = "Confirm permanent profile deletion?"
		_, err = j.ask(ctx, p)
	}
	return err
}

func (m *model) runInstall(event sgp22v3.EventEntry) tea.Cmd {
	f := m.install
	transferICCID, eid, tac := f.transferICCID, f.destinationEID, f.destinationTAC
	rpm, pollICCID := f.rpm, f.pollICCID
	recoveryICCID := f.recoveryICCID
	activation, server, device, discovery := f.activation, f.server, f.device, f.discovery
	processingEvent := f.page == eventsPage
	confirmation := f.form.confirmation
	missingMatching := f.form.matching == "" && activation != ""
	f.stage = ""
	if processingEvent {
		f.host = event.Address
	}
	f.activation = ""
	return m.installCommand(false, func(j *installJob, card app.Session) installFinished {
		var res installFinished
		switch {
		case rpm:
			opts := lpa.RPMOptions{Device: device, Confirm: j.confirmRPM}
			var results []lpa.RPMResult
			var err error
			if pollICCID != "" {
				results, err = card.PollProfile(j.ctx, pollICCID, opts)
			} else {
				results, err = card.RunRPM(j.ctx, activation, opts)
			}
			res.result.RPM = results
			res.result.NotificationPending = errors.Is(err, lpa.ErrNotificationPending)
			res.err = err
		case transferICCID != "":
			res.transferCode, res.err = card.Transfer(j.ctx, transferICCID, lpa.TransferOptions{Device: device, TargetEID: eid, TargetTAC: tac, Confirm: j.confirmTransfer, GetConfirmationCode: j.options(device, confirmation).GetConfirmationCode})
		case recoveryICCID != "":
			res.result, res.err = card.Recover(j.ctx, recoveryICCID, j.options(device, confirmation), lpa.RPMOptions{Confirm: j.confirmRPM})
		case processingEvent:
			res.entries, res.result, res.err = card.ProcessEvent(j.ctx, event, j.options(device, confirmation), lpa.RPMOptions{Device: device, Confirm: j.confirmRPM})
		case discovery:
			res.entries, res.err = card.DiscoverEvents(j.ctx, server, device)
			if res.entries == nil && res.err == nil {
				res.entries = []sgp22v3.EventEntry{}
			}
		default:
			res.result, res.err = card.Download(j.ctx, activation, j.options(device, confirmation), lpa.RPMOptions{Confirm: j.confirmRPM})
			// A missing matching ID may be valid for EID-bound orders. Ask for
			// it only after the server declines that lookup, before consent.
			var details *sgp22.StatusCodeData
			if !j.consentReached && !res.result.Installed && missingMatching && errors.As(res.err, &details) {
				res.requestMatching = details.SubjectCode == "8.2.6" || (details.SubjectCode == "8.1.1" && details.ReasonCode == "2.2")
			}
		}
		return res
	})
}

func (m *model) resendInstallNotification() tea.Cmd {
	return m.installCommand(true, func(j *installJob, card app.Session) installFinished {
		return installFinished{err: card.SendNotifications(j.ctx)}
	})
}

func (m *model) installCommand(resend bool, do func(*installJob, app.Session) installFinished) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	job := &installJob{ctx: ctx, cancel: cancel, updates: make(chan installPrompt)}
	conn := m.conn
	f := m.install
	f.job = job
	f.page, f.input, f.status = progressPage, "", "Contacting card…"
	work := func() tea.Msg {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		if ctx.Err() != nil {
			return installFinished{job: job, resend: resend, err: ctx.Err()}
		}
		if conn.closed || conn.card == nil {
			return installFinished{job: job, resend: resend, err: errors.New("card session closed")}
		}
		res := do(job, conn.card)
		if res.result.Installed {
			res.freeStorage = readFreeStorage(conn.card)
		}
		res.job, res.resend = job, resend
		return res
	}
	return tea.Batch(work, job.listen)
}
