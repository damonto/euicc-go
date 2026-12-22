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
	sgp22 "github.com/damonto/euicc-go/v2"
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

func (c command) deleteProfile(ctx context.Context, card app.Session, in io.Reader, diag io.Writer) error {
	if !c.yes {
		p := newPrompts(ctx, in, diag)
		answer, err := p.line(ctx, "Permanently delete profile "+c.iccid+"? Type yes to continue: ", false)
		if err != nil {
			return err
		}
		if answer != "yes" {
			return errors.New("profile deletion canceled")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return card.Delete(c.iccid)
}

func (c command) listNotifications(card app.Session, out io.Writer) error {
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

func (c command) installOptions(p *prompts) *lpa.DownloadOptions {
	return &lpa.DownloadOptions{
		Device:     c.info,
		OnProgress: func(stage lpa.DownloadStage) { fmt.Fprintln(p.out, stage) },
		Confirm: func(ctx context.Context, profile *sgp22.ProfileInfo, strong bool) error {
			if strong {
				return fmt.Errorf("trusted device confirmation required: %w", lpa.ErrPostponed)
			}
			label := fmt.Sprintf("Install %s from %s (ICCID %s)?", cell(profile.ProfileName), cell(profile.ServiceProviderName), profile.ICCID)
			if c.yes {
				fmt.Fprintln(p.out, label)
				return nil
			}
			return p.confirm(ctx, label)
		},
	}
}

func (c command) download(ctx context.Context, card app.Session, in io.Reader, out, diag io.Writer) error {
	opts := c.installOptions(newPrompts(ctx, in, diag))
	opts.GetConfirmationCode = func(context.Context) (string, error) {
		if c.confirmationCode == "" {
			return "", fmt.Errorf("operator requires --confirmation-code: %w", lpa.ErrPostponed)
		}
		return c.confirmationCode, nil
	}
	result, err := card.Download(ctx, c.activationCode, opts)
	return reportInstall(out, diag, result, err)
}

func (c command) processEvent(ctx context.Context, card app.Session, in io.Reader, out, diag io.Writer) error {
	p := newPrompts(ctx, in, diag)
	opts := c.installOptions(p)
	opts.GetConfirmationCode = func(ctx context.Context) (string, error) {
		return p.line(ctx, "Operator confirmation code: ", true)
	}
	entries, result, err := card.ProcessEvent(ctx, sgp22.EventEntry{Address: c.server, EventID: c.eventID}, opts)
	if err == nil && entries != nil {
		return printEvents(out, entries, false)
	}
	return reportInstall(out, diag, result, err)
}

func reportInstall(out, diag io.Writer, result app.InstallResult, err error) error {
	if result.Installed {
		_, writeErr := fmt.Fprintln(out, "Installed profile", result.ISDPAID)
		err = errors.Join(err, writeErr)
	}
	if result.NotificationPending {
		fmt.Fprintln(diag, "Installation notification pending. Retry with euicc notification send using the same device.")
	}
	return err
}

func printEvents(out io.Writer, events []sgp22.EventEntry, asJSON bool) error {
	if asJSON {
		if events == nil {
			events = []sgp22.EventEntry{}
		}
		return json.NewEncoder(out).Encode(events)
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "HOST\tEVENT_ID")
	for _, event := range events {
		fmt.Fprintf(tw, "%s\t%s\n", cell(event.Address), cell(event.EventID))
	}
	return tw.Flush()
}
