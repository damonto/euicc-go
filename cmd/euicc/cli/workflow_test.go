package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	sgp22 "github.com/damonto/euicc-go/v2"
)

type workflowCard struct {
	app.Session
	deleted, activation, confirmation string
	event                             sgp22.EventEntry
	strong                            bool
}

func (c *workflowCard) Delete(id string) error { c.deleted = id; return nil }
func (c *workflowCard) Download(ctx context.Context, code string, opts *lpa.DownloadOptions) (app.InstallResult, error) {
	c.activation = code
	opts.OnProgress(lpa.DownloadStageAuthenticateClient)
	if err := opts.Confirm(ctx, &sgp22.ProfileInfo{ProfileName: "Travel", ServiceProviderName: "Carrier"}, c.strong); err != nil {
		return app.InstallResult{}, err
	}
	var err error
	c.confirmation, err = opts.GetConfirmationCode(ctx)
	if err != nil {
		return app.InstallResult{}, err
	}
	return app.InstallResult{Installed: true, NotificationPending: true, ISDPAID: "01"}, lpa.ErrNotificationPending
}
func (c *workflowCard) ProcessEvent(ctx context.Context, e sgp22.EventEntry, opts *lpa.DownloadOptions) ([]sgp22.EventEntry, app.InstallResult, error) {
	c.event = e
	return []sgp22.EventEntry{{Address: "next.example.com", EventID: "next"}}, app.InstallResult{}, nil
}

func TestDownloadUsesArgumentsAndReportsPendingReceipt(t *testing.T) {
	c, err := parse([]string{"--identity", "12345678", "profile", "download",
		"--smdp", "dp.example", "--activation-code", "SECRET-ID", "--confirmation-code", "secret-operator-code"})
	if err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	card := &workflowCard{}
	err = c.execute(t.Context(), card, strings.NewReader("y\n"), &out, &diag)
	if !errors.Is(err, lpa.ErrNotificationPending) || card.activation != "LPA:1$dp.example$SECRET-ID" || card.confirmation != "secret-operator-code" {
		t.Fatalf("download arguments or receipt error: %v", err)
	}
	if !strings.Contains(out.String(), "Installed profile 01") || !strings.Contains(diag.String(), "notification send") || !strings.Contains(diag.String(), "Travel from Carrier") {
		t.Fatalf("output %q, diagnostics %q", out.String(), diag.String())
	}
	if strings.Contains(strings.ToLower(out.String()+diag.String()), "secret-") {
		t.Fatal("download credential in output")
	}
}

func TestDownloadConsent(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		yes, strong bool
		want        error
	}{
		{name: "uppercase", input: "Y\n", want: lpa.ErrNotificationPending},
		{name: "reject", input: "n\n", want: lpa.ErrRejected},
		{name: "empty line", input: "\n", want: lpa.ErrRejected},
		{name: "end of input", want: lpa.ErrPostponed},
		{name: "retry invalid input", input: "maybe\ny\n", want: lpa.ErrNotificationPending},
		{name: "scripted", yes: true, want: lpa.ErrNotificationPending},
		{name: "trusted consent required", yes: true, strong: true, want: lpa.ErrPostponed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--identity", "12345678", "profile", "download",
				"--activation-code", "LPA:1$dp.example$ID", "--confirmation-code", "1234"}
			if tc.yes {
				args = append([]string{"--yes"}, args...)
			}
			c, err := parse(args)
			if err != nil {
				t.Fatal(err)
			}
			err = c.execute(t.Context(), &workflowCard{strong: tc.strong}, strings.NewReader(tc.input), io.Discard, io.Discard)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestDownloadMissingRequiredConfirmationCode(t *testing.T) {
	c, err := parse([]string{"--identity", "12345678", "profile", "download", "--activation-code", "LPA:1$dp.example$ID"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.execute(t.Context(), &workflowCard{}, strings.NewReader("y\nnot-a-credential\n"), io.Discard, io.Discard)
	if !errors.Is(err, lpa.ErrPostponed) || !strings.Contains(err.Error(), "--confirmation-code") {
		t.Fatalf("missing confirmation code: %v", err)
	}
}

func TestDeleteChecksConsent(t *testing.T) {
	const id = "0123456789012345678"
	c, err := parse([]string{"profile", "delete", id})
	if err != nil {
		t.Fatal(err)
	}
	card := &workflowCard{}
	if err := c.execute(t.Context(), card, strings.NewReader("no\n"), io.Discard, io.Discard); err == nil || card.deleted != "" {
		t.Fatalf("rejected deletion: %v", err)
	}
	if err := c.execute(t.Context(), card, strings.NewReader("yes\n"), io.Discard, io.Discard); err != nil || card.deleted != id {
		t.Fatalf("confirmed deletion: %v", err)
	}
}

func TestFollowNestedDiscoveryEvent(t *testing.T) {
	c, err := parse([]string{"--identity", "12345678", "discovery", "process", "root.example.com", "first"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	card := &workflowCard{}
	if err := c.execute(t.Context(), card, strings.NewReader(""), &out, io.Discard); err != nil || card.event.Address != "root.example.com" || card.event.EventID != "first" || !strings.Contains(out.String(), "next.example.com") {
		t.Fatalf("discovery event: %q %v", out.String(), err)
	}
}
