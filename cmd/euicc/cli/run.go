package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/damonto/euicc-go/cmd/euicc/app"
)

func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, backend app.Backend) int {
	cmd, err := parse(args)
	if errors.Is(err, flag.ErrHelp) {
		if _, err := io.WriteString(stdout, help); err != nil {
			fmt.Fprintf(stderr, "euicc: %v\n", err)
			return 1
		}
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "euicc: %v\nSee euicc --help for usage.\n", err)
		return 2
	}

	var devices []app.Device
	var discoveryErr error
	if cmd.name == "device list" || cmd.driver == "" || cmd.device == "" {
		devices, discoveryErr = backend.Discover(ctx)
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintf(stderr, "euicc: %v\n", err)
		return 1
	}
	if cmd.name == "device list" {
		err = errors.Join(printDevices(ctx, backend, stdout, cmd.json, devices), discoveryErr)
	} else {
		target, errResolve := app.Resolve(devices, discoveryErr, cmd.driver, cmd.device, cmd.slot)
		if errResolve != nil {
			fmt.Fprintf(stderr, "euicc: %v\n", errResolve)
			for _, d := range devices {
				fmt.Fprintf(stderr, "  %s  %s\n", cell(d.Driver), cell(d.Device))
			}
			return 2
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

func printDevices(ctx context.Context, backend app.Backend, out io.Writer, asJSON bool, devices []app.Device) error {
	entries := make([]deviceEntry, 0, len(devices))
	for _, d := range devices {
		if err := ctx.Err(); err != nil {
			return err
		}
		active, err := backend.PreviewProfiles(ctx, app.Target{Device: d})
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
	if asJSON {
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

func (c command) execute(ctx context.Context, card app.Session, stdin io.Reader, out, diag io.Writer) error {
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
		fmt.Fprintln(tw, "ICCID\tSTATE\tNAME\tPROVIDER")
		for _, p := range profiles {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.ICCID, p.State, cell(cmp.Or(p.Nickname, p.Name)), cell(p.Provider))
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
	case "profile enable":
		return card.Enable(c.iccid)
	case "profile disable":
		return card.Disable(c.iccid)
	case "profile rename":
		return card.Rename(c.iccid, c.nickname)
	case "profile delete":
		return c.deleteProfile(ctx, card, stdin, diag)
	case "notification list":
		return c.listNotifications(card, out)
	case "notification send":
		return card.SendNotifications(ctx)
	case "discovery list":
		entries, err := card.DiscoverEvents(ctx, c.server, c.info)
		if err != nil {
			return err
		}
		return printEvents(out, entries, c.json)
	case "profile download":
		return c.download(ctx, card, stdin, out, diag)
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
