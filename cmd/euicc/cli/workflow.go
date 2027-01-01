package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

type prompts struct {
	input    *bufio.Reader
	terminal *os.File
	out      io.Writer
}

func newPrompts(ctx context.Context, in io.Reader, out io.Writer) *prompts {
	p := &prompts{input: bufio.NewReader(promptInput(ctx, in)), out: out}
	if f, ok := in.(*os.File); ok && term.IsTerminal(f.Fd()) {
		p.terminal = f
	}
	return p
}

func (p *prompts) line(ctx context.Context, label string, secret bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := fmt.Fprint(p.out, label); err != nil {
		return "", err
	}
	if secret && p.terminal != nil {
		value, err := p.secret()
		fmt.Fprintln(p.out)
		return value, err
	}
	value, err := p.input.ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && value != "") {
		return "", err
	}
	return strings.TrimRight(value, "\r\n"), nil
}

func (p *prompts) confirm(ctx context.Context, label string) error {
	prompt := label + " [y/N] "
	for {
		answer, err := p.line(ctx, prompt, false)
		if err != nil {
			return errors.Join(lpa.ErrPostponed, err)
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "y", "yes":
			return nil
		case "n", "no", "":
			return lpa.ErrRejected
		}
		prompt = "Enter y or n: "
	}
}

func (p *prompts) confirmationCode(ctx context.Context) (string, error) {
	return p.line(ctx, "Operator confirmation code: ", true)
}

func (c Command) resetCard(ctx context.Context, card app.Session, p *prompts) error {
	var operations []string
	if c.reset.DeleteOperationalProfiles {
		operations = append(operations, "delete operational profiles")
	}
	if c.reset.DeleteFieldLoadedTestProfiles {
		operations = append(operations, "delete field-loaded test profiles")
	}
	if c.reset.ResetDefaultSMDPAddress {
		operations = append(operations, "restore the default SM-DP+ address")
	}
	if err := p.confirm(ctx, "Reset card to "+strings.Join(operations, ", ")+"?"); err != nil {
		return err
	}
	id, err := card.EID(ctx)
	if err != nil {
		return err
	}
	answer, err := p.line(ctx, "Type the card EID "+id+" to confirm: ", false)
	if err != nil {
		return err
	}
	if id == "" || answer != id {
		return lpa.ErrRejected
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return card.MemoryReset(ctx, c.reset)
}

func (c Command) deleteProfile(ctx context.Context, card app.Session, in io.Reader, diag io.Writer) error {
	p := newPrompts(ctx, in, diag)
	if err := p.confirm(ctx, "Permanently delete profile "+c.iccid+"?"); err != nil {
		return err
	}
	answer, err := p.line(ctx, "This removes the installed profile. Type its ICCID to confirm: ", false)
	if err != nil {
		return errors.Join(lpa.ErrPostponed, err)
	}
	if answer != c.iccid {
		return lpa.ErrRejected
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return card.Delete(ctx, c.iccid)
}

func (c Command) installOptions(p *prompts) *lpa.DownloadOptions {
	return &lpa.DownloadOptions{
		RPM:        &lpa.RPMOptions{Confirm: p.confirmRPM},
		Device:     c.info,
		OnProgress: func(stage lpa.DownloadStage) { fmt.Fprintln(p.out, stage) },
		Confirm: func(ctx context.Context, profile *sgp22.ProfileInfo, strong bool) error {
			if message := app.ProviderMessage(profile.V3.ServiceProviderMessage); message != "" {
				fmt.Fprintln(p.out, message)
			}
			label := fmt.Sprintf("Install %s from %s (ICCID %s)?", cell(profile.ProfileName), cell(profile.ServiceProviderName), profile.ICCID)
			if strong {
				if p.terminal == nil {
					return fmt.Errorf("strong confirmation requires an interactive terminal: %w", lpa.ErrPostponed)
				}
				if profile.ProfilePolicyRules.DisablingNotAllowed {
					fmt.Fprintln(p.out, "This profile may prevent disabling under the operator policy.")
				}
				if profile.ProfilePolicyRules.DeletionNotAllowed {
					fmt.Fprintln(p.out, "This profile may prevent deletion under the operator policy.")
				}
				if err := p.confirm(ctx, label); err != nil {
					return err
				}
				return p.confirm(ctx, "Confirm installation under the displayed policy?")
			}
			if c.yes {
				fmt.Fprintln(p.out, label)
				return nil
			}
			return p.confirm(ctx, label)
		},
	}
}

func (c Command) download(ctx context.Context, card app.Session, p *prompts) (*lpa.ProfileResult, error) {
	opts := c.installOptions(p)
	opts.GetConfirmationCode = func(context.Context) (string, error) {
		if c.confirmationCode == "" {
			return "", fmt.Errorf("operator requires --confirmation-code: %w", lpa.ErrPostponed)
		}
		return c.confirmationCode, nil
	}
	return card.Download(ctx, c.activationCode, opts)
}

func (c Command) processEvent(ctx context.Context, card app.Session, in io.Reader, diag io.Writer) (any, error) {
	p := newPrompts(ctx, in, diag)
	opts := c.installOptions(p)
	opts.GetConfirmationCode = p.confirmationCode
	result, err := card.ProcessEvent(ctx, sgp22.EventEntry{Address: c.server, EventID: c.eventID, SourceOID: c.eventSource, EventType: c.eventType}, opts)
	if err == nil && result != nil && result.Events != nil {
		return result.Events, nil
	}
	return installReport(diag, result, err)
}

func (c Command) runRPM(ctx context.Context, card app.Session, p *prompts) ([]lpa.RPMResult, error) {
	opts := lpa.RPMOptions{Confirm: p.confirmRPM}
	if c.name == cmdProfileUpdate {
		return card.PollProfile(ctx, c.iccid, c.info, opts)
	}
	return card.RunRPM(ctx, c.activationCode, c.info, opts)
}

func (p *prompts) confirmRPM(ctx context.Context, commands []lpa.RPMCommand) error {
	strong := false
	for _, cmd := range commands {
		fmt.Fprintln(p.out, cell(app.RPMCommandLabel(cmd)))
		strong = strong || cmd.Strong
	}
	if strong && p.terminal == nil {
		return fmt.Errorf("strong RPM confirmation requires an interactive terminal: %w", lpa.ErrPostponed)
	}
	if err := p.confirm(ctx, "Execute these remote profile commands?"); err != nil {
		return err
	}
	if strong {
		return p.confirm(ctx, "Confirm permanent profile deletion?")
	}
	return nil
}

type transferResult struct {
	ICCID          string `json:"iccid"`
	ActivationCode string `json:"activation_code"`
}

func (p *prompts) confirmTransfer(ctx context.Context, profile *sgp22.ProfileInfo, message *sgp22.LocalisedTextMessage) error {
	if p.terminal == nil {
		return fmt.Errorf("device change requires an interactive terminal: %w", lpa.ErrPostponed)
	}
	if note := app.ProviderMessage(message); note != "" {
		fmt.Fprintln(p.out, note)
	}
	if err := p.confirm(ctx, "Transfer "+cell(profile.ProfileName)+" ("+profile.ICCID.String()+") to the new device?"); err != nil {
		return err
	}
	return p.confirm(ctx, "Confirm transfer, including disabling or removing the source profile if required?")
}

func (c Command) transfer(ctx context.Context, card app.Session, in io.Reader, out, diag io.Writer) error {
	p := newPrompts(ctx, in, diag)
	opts := lpa.TransferOptions{
		Device: c.info, TargetEID: c.targetEID, TargetTAC: c.targetTAC,
		Confirm: p.confirmTransfer, GetConfirmationCode: p.confirmationCode,
	}
	if _, err := io.WriteString(out, "["); err != nil {
		return err
	}
	separator := ""
	var failures []error
	for _, id := range c.transferIDs {
		if err := ctx.Err(); err != nil {
			if !errors.Is(errors.Join(failures...), err) {
				failures = append(failures, err)
			}
			break
		}
		code, err := card.Transfer(ctx, id, opts)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", id, err))
			continue
		}
		entry, err := json.Marshal(transferResult{ICCID: id, ActivationCode: code})
		if err == nil {
			_, err = fmt.Fprintf(out, "%s%s", separator, entry)
		}
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		separator = ","
	}
	_, err := io.WriteString(out, "]\n")
	return errors.Join(append(failures, err)...)
}

type rpmPackage struct {
	CommandCount int          `json:"command_count"`
	Outcomes     []rpmOutcome `json:"outcomes"`
}

type rpmOutcome struct {
	Action        lpa.RPMAction `json:"action"`
	ICCID         string        `json:"iccid,omitempty"`
	Code          int           `json:"code"`
	ProfileICCIDs []string      `json:"profile_iccids,omitempty"`
}

type profileReport struct {
	Installed           bool         `json:"installed"`
	NotificationPending bool         `json:"notification_pending"`
	ISDPAID             string       `json:"isdp_aid,omitempty"`
	Packages            []rpmPackage `json:"rpm,omitempty"`
}

func installReport(diag io.Writer, result *lpa.ProfileResult, err error) (any, error) {
	pending := errors.Is(err, lpa.ErrNotificationPending)
	if pending {
		fmt.Fprintln(diag, "Retry with euicc notification send using the same device.")
	}
	if result == nil || err != nil && !result.Installed && !pending && len(result.RPM) == 0 {
		return nil, err
	}
	report := profileReport{Installed: result.Installed, NotificationPending: pending, ISDPAID: result.ISDPAID().String()}
	for _, pkg := range result.RPM {
		item := rpmPackage{CommandCount: len(pkg.Commands), Outcomes: make([]rpmOutcome, 0, len(pkg.Outcomes))}
		for _, outcome := range pkg.Outcomes {
			entry := rpmOutcome{Action: outcome.Action, ICCID: outcome.ICCID, Code: outcome.Code}
			for _, profile := range outcome.Profiles {
				entry.ProfileICCIDs = append(entry.ProfileICCIDs, profile.ICCID.String())
			}
			item.Outcomes = append(item.Outcomes, entry)
		}
		report.Packages = append(report.Packages, item)
	}
	return report, err
}
