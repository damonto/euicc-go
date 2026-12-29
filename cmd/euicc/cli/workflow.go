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
	"text/tabwriter"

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
	return card.Delete(c.iccid)
}

func (c Command) listNotifications(card app.Session, out io.Writer) error {
	items, err := card.Notifications()
	if err != nil {
		return err
	}
	if c.json {
		if items == nil {
			items = []app.Notification{}
		}
		return json.NewEncoder(out).Encode(items)
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SEQUENCE\tOPERATION\tICCID\tADDRESS")
	for _, n := range items {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", n.Sequence, n.Operation, n.ICCID, cell(n.Address))
	}
	return tw.Flush()
}

func (c Command) installOptions(p *prompts) *lpa.DownloadOptions {
	return &lpa.DownloadOptions{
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

func (c Command) download(ctx context.Context, card app.Session, in io.Reader, out, diag io.Writer) error {
	p := newPrompts(ctx, in, diag)
	opts := c.installOptions(p)
	opts.GetConfirmationCode = func(context.Context) (string, error) {
		if c.confirmationCode == "" {
			return "", fmt.Errorf("operator requires --confirmation-code: %w", lpa.ErrPostponed)
		}
		return c.confirmationCode, nil
	}
	result, err := card.Download(ctx, c.activationCode, opts, lpa.RPMOptions{Confirm: p.confirmRPM})
	return reportInstall(out, diag, result, err)
}

func (c Command) processEvent(ctx context.Context, card app.Session, in io.Reader, out, diag io.Writer) error {
	p := newPrompts(ctx, in, diag)
	opts := c.installOptions(p)
	opts.GetConfirmationCode = func(ctx context.Context) (string, error) {
		return p.line(ctx, "Operator confirmation code: ", true)
	}
	entries, result, err := card.ProcessEvent(ctx, sgp22.EventEntry{Address: c.server, EventID: c.eventID, SourceOID: c.eventSource, EventType: c.eventType}, opts, lpa.RPMOptions{Device: c.info, Confirm: p.confirmRPM})
	if err == nil && entries != nil {
		return printEvents(out, entries, false, c.version)
	}
	return reportInstall(out, diag, result, err)
}

func (c Command) runRPM(ctx context.Context, card app.Session, in io.Reader, out, diag io.Writer) error {
	p := newPrompts(ctx, in, diag)
	opts := lpa.RPMOptions{Device: c.info, Confirm: p.confirmRPM}
	var results []lpa.RPMResult
	var err error
	if c.name == "profile update" {
		results, err = card.PollProfile(ctx, c.iccid, opts)
	} else {
		results, err = card.RunRPM(ctx, c.activationCode, opts)
	}
	return reportInstall(out, diag, app.InstallResult{RPM: results, NotificationPending: errors.Is(err, lpa.ErrNotificationPending)}, err)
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

func (c Command) transfer(ctx context.Context, card app.Session, in io.Reader, out, diag io.Writer) error {
	p := newPrompts(ctx, in, diag)
	opts := lpa.TransferOptions{Device: c.info, TargetEID: c.targetEID, TargetTAC: c.targetTAC, Confirm: func(ctx context.Context, profile *sgp22.ProfileInfo, message *sgp22.LocalisedTextMessage) error {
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
	}, GetConfirmationCode: func(ctx context.Context) (string, error) { return p.line(ctx, "Operator confirmation code: ", true) }}
	var failures []error
	for _, id := range c.transferIDs {
		if ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err())...)
		}
		code, err := card.Transfer(ctx, id, opts)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", id, err))
			continue
		}
		if _, err = fmt.Fprintln(out, id, code); err != nil {
			return errors.Join(append(failures, err)...)
		}
	}
	return errors.Join(failures...)
}

func reportInstall(out, diag io.Writer, result app.InstallResult, err error) error {
	for _, line := range app.RPMResultLines(result.RPM) {
		if _, writeErr := fmt.Fprintln(out, line); writeErr != nil {
			return errors.Join(err, writeErr)
		}
	}
	if result.Installed {
		_, writeErr := fmt.Fprintln(out, "Installed profile", result.ISDPAID)
		err = errors.Join(err, writeErr)
	}
	if result.NotificationPending {
		fmt.Fprintln(diag, "Notification pending. Retry with euicc notification send using the same device.")
	}
	return err
}

func printEvents(out io.Writer, events []sgp22.EventEntry, asJSON bool, version lpa.Version) error {
	if asJSON {
		if events == nil {
			events = []sgp22.EventEntry{}
		}
		return json.NewEncoder(out).Encode(events)
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	if version == lpa.V2 {
		fmt.Fprintln(tw, "HOST\tEVENT_ID")
		for _, event := range events {
			fmt.Fprintf(tw, "%s\t%s\n", cell(event.Address), cell(event.EventID))
		}
		return tw.Flush()
	}
	fmt.Fprintln(tw, "HOST\tEVENT_ID\tSOURCE_OID\tEVENT_TYPE")
	for _, event := range events {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\n", cell(event.Address), cell(event.EventID), cell(event.SourceOID), event.EventType)
	}
	return tw.Flush()
}
