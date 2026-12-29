package cli

import (
	"bytes"
	"cmp"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
)

// Usage prints help or a parse error and returns the corresponding exit code.
func Usage(err error, stdout, stderr io.Writer) int {
	if errors.Is(err, flag.ErrHelp) {
		if _, err := io.WriteString(stdout, help); err != nil {
			fmt.Fprintf(stderr, "euicc: %v\n", err)
			return 1
		}
		return 0
	}
	fmt.Fprintf(stderr, "euicc: %v\nSee euicc --help for usage.\n", err)
	return 2
}

// Run parses and runs a non-interactive CLI command.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, backend app.Backend) int {
	cmd, err := Parse(args)
	if err != nil {
		return Usage(err, stdout, stderr)
	}
	return cmd.Run(ctx, stdin, stdout, stderr, backend)
}

// Run executes a parsed CLI command without entering the terminal UI.
func (cmd Command) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, backend app.Backend) int {
	if cmd.name == "" {
		return Usage(errors.New("a command is required"), stdout, stderr)
	}

	var devices []app.Device
	var discoveryErr, err error
	if cmd.name == "device list" || cmd.driver == "" || cmd.device == "" {
		devices, discoveryErr = backend.Discover(ctx)
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintf(stderr, "euicc: %v\n", err)
		return 1
	}
	if cmd.name == "device list" {
		err = errors.Join(cmd.printDevices(ctx, backend, stdout, devices), discoveryErr)
	} else {
		target, errResolve := app.Resolve(devices, discoveryErr, cmd.driver, cmd.device, cmd.slot)
		if errResolve == nil {
			target, errResolve = target.WithPort(cmd.mep, cmd.port)
		}
		if errResolve != nil {
			fmt.Fprintf(stderr, "euicc: %v\n", errResolve)
			for _, d := range devices {
				fmt.Fprintf(stderr, "  %s  %s\n", cell(d.Driver), cell(d.Device))
			}
			return 2
		}
		target.Version = cmd.version
		if cmd.testCI != "" {
			target.RootCAs, err = loadTestCI(cmd.testCI)
			if err != nil {
				fmt.Fprintf(stderr, "euicc: --test-ci: %v\n", err)
				return 2
			}
		}
		var card app.Session
		card, err = backend.Open(target)
		if err == nil {
			err = errors.Join(cmd.execute(ctx, card, stdin, stdout, stderr), card.Close())
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "euicc: %v\n", err)
		return 1
	}
	return 0
}

func loadTestCI(path string) (*x509.CertPool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if block, rest := pem.Decode(data); block != nil {
		if block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
			return nil, errors.New("expected one PEM CA certificate")
		}
		data = block.Bytes
	}
	cert, err := x509.ParseCertificate(data)
	if err != nil {
		return nil, err
	}
	if !cert.IsCA || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, errors.New("expected a certificate-signing CA")
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return roots, nil
}

// Render card-supplied names as a single line in terminal output.
func cell(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

type deviceEntry struct {
	app.Device
	ActiveProfiles []app.ActiveProfile `json:"active_profiles"`
	PreviewError   string              `json:"preview_error,omitempty"`
}

func (cmd Command) printDevices(ctx context.Context, backend app.Backend, out io.Writer, devices []app.Device) error {
	entries := make([]deviceEntry, 0, len(devices))
	for _, d := range devices {
		if err := ctx.Err(); err != nil {
			return err
		}
		active, err := backend.PreviewProfiles(ctx, app.Target{Device: d, Version: cmd.version})
		entry := deviceEntry{Device: d, ActiveProfiles: active}
		if err != nil {
			entry.PreviewError = err.Error()
		} else if active == nil {
			entry.ActiveProfiles = []app.ActiveProfile{}
		}
		entries = append(entries, entry)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if cmd.json {
		return json.NewEncoder(out).Encode(entries)
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "DRIVER\tDEVICE\tACTIVE PROFILE")
	for _, entry := range entries {
		var summaries []string
		for _, p := range entry.ActiveProfiles {
			summaries = append(summaries, cell(p.Summary()))
		}
		if entry.PreviewError != "" {
			summaries = append(summaries, "Unavailable: "+cell(entry.PreviewError))
		}
		if len(summaries) == 0 {
			summaries = append(summaries, "No active profile")
		}
		label := cell(entry.DisplayName())
		if entry.DisplayName() != entry.Device.Device {
			label += " (" + cell(entry.Device.Device) + ")"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", cell(entry.Driver), label, strings.Join(summaries, " / "))
	}
	return tw.Flush()
}

func (c Command) execute(ctx context.Context, card app.Session, stdin io.Reader, out, diag io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch c.name {
	case "card info":
		info, err := card.CardInfo()
		if err != nil && len(info.ReadErrors) == 0 {
			return err
		}
		if c.json {
			return errors.Join(err, json.NewEncoder(out).Encode(info))
		}
		return errors.Join(err, printFields(out, app.CardFields(info)))
	case "card set-default", "card clear-default":
		return card.SetDefaultDPAddress(c.server, c.allowedCI)
	case "card reset":
		p := newPrompts(ctx, stdin, diag)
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
		id, err := card.EID()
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
		return card.MemoryReset(c.reset)
	case "profile list":
		profiles, err := card.Profiles()
		if err != nil {
			return err
		}
		if c.json {
			if profiles == nil {
				profiles = []app.Profile{}
			}
			return json.NewEncoder(out).Encode(profiles)
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ICCID\tSTATE\tPORT\tNAME\tPROVIDER")
		for _, p := range profiles {
			port := ""
			if p.Port != nil {
				port = fmt.Sprint(*p.Port)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", p.ICCID, p.State, port, cell(cmp.Or(p.Nickname, p.Name)), cell(p.Provider))
		}
		return tw.Flush()
	case "profile show":
		p, err := card.Profile(c.iccid)
		if err != nil {
			return err
		}
		if c.json {
			return json.NewEncoder(out).Encode(p)
		}
		return printFields(out, app.ProfileFields(p))
	case "profile enable", "profile disable":
		if !c.yes {
			p := newPrompts(ctx, stdin, diag)
			if err := p.confirm(ctx, c.name+" "+c.iccid+"? This may change network connectivity."); err != nil {
				return err
			}
		}
		port, err := card.Switch(ctx, c.iccid, c.name == "profile enable")
		if err == nil && port != nil {
			_, err = fmt.Fprintf(out, "eSIM port %d\n", *port)
		}
		return err
	case "profile rename":
		return card.Rename(c.iccid, c.nickname)
	case "profile delete":
		return c.deleteProfile(ctx, card, stdin, diag)
	case "notification list":
		return c.listNotifications(card, out)
	case "profile transfer":
		return c.transfer(ctx, card, stdin, out, diag)
	case "rpm run", "profile update":
		return c.runRPM(ctx, card, stdin, out, diag)
	case "notification send":
		return card.SendNotifications(ctx)
	case "discovery list":
		entries, err := card.DiscoverEvents(ctx, c.server, c.info)
		if err != nil {
			return err
		}
		return printEvents(out, entries, c.json, c.version)
	case "profile download":
		return c.download(ctx, card, stdin, out, diag)
	case "profile recover":
		prompts := newPrompts(ctx, stdin, diag)
		opts := c.installOptions(prompts)
		opts.GetConfirmationCode = func(ctx context.Context) (string, error) {
			return prompts.line(ctx, "Operator confirmation code: ", true)
		}
		result, err := card.Recover(ctx, c.iccid, opts, lpa.RPMOptions{Confirm: prompts.confirmRPM})
		return reportInstall(out, diag, result, err)
	case "discovery process":
		return c.processEvent(ctx, card, stdin, out, diag)
	default:
		return fmt.Errorf("unknown card operation %q", c.name)
	}
}

func printFields(out io.Writer, fields []app.InfoField) error {
	for _, field := range fields {
		if _, err := fmt.Fprintf(out, "%s: %s\n", cell(field.Label), cell(field.Value)); err != nil {
			return err
		}
	}
	return nil
}
