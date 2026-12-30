package cli

import (
	"bytes"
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
	"unicode"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
)

// Usage writes requested help to helpOut or a parse error to stderr.
func Usage(err error, helpOut, stderr io.Writer) int {
	if errors.Is(err, flag.ErrHelp) {
		if _, err := io.WriteString(helpOut, help); err != nil {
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
		return Usage(err, stderr, stderr)
	}
	return cmd.Run(ctx, stdin, stdout, stderr, backend)
}

// Run executes a parsed CLI command without entering the terminal UI.
func (cmd Command) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, backend app.Backend) int {
	if cmd.name == "" {
		return Usage(errors.New("a command is required"), stderr, stderr)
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
		entries, previewErr := listResult(cmd.deviceEntries(ctx, backend, devices))
		err = writeResult(stdout, entries, errors.Join(previewErr, discoveryErr))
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

func (cmd Command) deviceEntries(ctx context.Context, backend app.Backend, devices []app.Device) ([]deviceEntry, error) {
	entries := make([]deviceEntry, 0, len(devices))
	for _, d := range devices {
		if err := ctx.Err(); err != nil {
			return nil, err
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
		return nil, err
	}
	return entries, nil
}

func (c Command) execute(ctx context.Context, card app.Session, stdin io.Reader, out, diag io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.name == "profile transfer" {
		return c.transfer(ctx, card, stdin, out, diag)
	}
	value, err := c.cardResult(ctx, card, stdin, diag)
	return writeResult(out, value, err)
}

func writeResult(out io.Writer, value any, err error) error {
	if value == nil {
		if err != nil {
			return err
		}
		value = struct{}{}
	}
	return errors.Join(err, json.NewEncoder(out).Encode(value))
}

func (c Command) cardResult(ctx context.Context, card app.Session, stdin io.Reader, diag io.Writer) (any, error) {
	switch c.name {
	case "card info":
		info, err := card.CardInfo()
		if err != nil && len(info.ReadErrors) == 0 {
			return nil, err
		}
		return info, err
	case "card set-default", "card clear-default":
		return nil, card.SetDefaultDPAddress(c.server, c.allowedCI)
	case "card reset":
		return nil, c.resetCard(ctx, card, newPrompts(ctx, stdin, diag))
	case "profile list":
		return listResult(card.Profiles())
	case "profile show":
		profile, err := card.Profile(c.iccid)
		if err != nil {
			return nil, err
		}
		return profile, nil
	case "profile enable", "profile disable":
		if !c.yes {
			p := newPrompts(ctx, stdin, diag)
			if err := p.confirm(ctx, c.name+" "+c.iccid+"? This may change network connectivity."); err != nil {
				return nil, err
			}
		}
		port, err := card.Switch(ctx, c.iccid, c.name == "profile enable")
		if err != nil {
			return nil, err
		}
		return struct {
			Port *byte `json:"esim_port,omitempty"`
		}{Port: port}, nil
	case "profile rename":
		return nil, card.Rename(c.iccid, c.nickname)
	case "profile delete":
		return nil, c.deleteProfile(ctx, card, stdin, diag)
	case "notification list":
		return listResult(card.Notifications())
	case "rpm run", "profile update":
		result, err := c.runRPM(ctx, card, newPrompts(ctx, stdin, diag))
		return installReport(diag, result, err)
	case "notification send":
		return nil, card.SendNotifications(ctx)
	case "discovery list":
		return listResult(card.DiscoverEvents(ctx, c.server, c.info))
	case "profile download":
		result, err := c.download(ctx, card, newPrompts(ctx, stdin, diag))
		return installReport(diag, result, err)
	case "profile recover":
		prompts := newPrompts(ctx, stdin, diag)
		opts := c.installOptions(prompts)
		opts.GetConfirmationCode = prompts.confirmationCode
		result, err := card.Recover(ctx, c.iccid, opts, lpa.RPMOptions{Confirm: prompts.confirmRPM})
		return installReport(diag, result, err)
	case "discovery process":
		return c.processEvent(ctx, card, stdin, diag)
	default:
		return nil, fmt.Errorf("unknown card operation %q", c.name)
	}
}

func listResult[T any](items []T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []T{}
	}
	return items, nil
}
