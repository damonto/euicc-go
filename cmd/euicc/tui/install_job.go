package tui

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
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
	stage                          lpa.DownloadStage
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
	outcome         lpa.ProfileResult
	operation       installOperation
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
		RPM:    &lpa.RPMOptions{Confirm: j.confirmRPM},
		Device: device,
		OnProgress: func(stage lpa.DownloadStage) {
			select {
			case j.updates <- installPrompt{job: j, page: progressPage, stage: stage}:
			case <-j.ctx.Done():
			}
		},
		Confirm: func(ctx context.Context, p *sgp22.ProfileInfo, strong bool) error {
			j.consentReached = true
			prompt := installPrompt{page: consentPage, name: p.ProfileName, provider: p.ServiceProviderName, iccid: p.ICCID.String()}
			prompt.class = p.ProfileClass.String()
			prompt.providerMessage = app.ProviderMessage(p.V3.ServiceProviderMessage)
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
		GetConfirmationCode: j.confirmationCode(confirmation),
	}
}

func (j *installJob) confirmationCode(value string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if value != "" {
			return value, nil
		}
		return j.ask(ctx, installPrompt{page: codePage})
	}
}

func (j *installJob) confirmTransfer(ctx context.Context, profile *sgp22.ProfileInfo, message *sgp22.LocalisedTextMessage) error {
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

func (m *model) runInstall() tea.Cmd {
	f := m.install
	request := f.installRequest
	request.confirmation = f.form.confirmation
	f.activation = nil
	return m.startInstallJob(request)
}

func (m *model) startInstallJob(request installRequest) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	job := &installJob{ctx: ctx, cancel: cancel, updates: make(chan installPrompt)}
	conn := m.conn
	f := m.install
	f.job, f.stage = job, ""
	f.page, f.input, f.status = progressPage, "", "Contacting card…"
	work := func() tea.Msg {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		if ctx.Err() != nil {
			return installFinished{job: job, operation: request.operation, err: ctx.Err()}
		}
		if conn.closed || conn.card == nil {
			return installFinished{job: job, operation: request.operation, err: errors.New("card session closed")}
		}
		res := request.execute(job, conn.card)
		if res.outcome.Installed {
			res.freeStorage = readFreeStorage(ctx, conn.card)
		}
		res.job, res.operation = job, request.operation
		return res
	}
	return tea.Batch(work, job.listen)
}
