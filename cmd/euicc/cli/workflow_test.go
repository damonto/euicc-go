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
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type workflowCard struct {
	app.Session
	deleted, activation, confirmation string
	event                             sgp22v3.EventEntry
	strong                            bool
}

func (c *workflowCard) Delete(id string) error { c.deleted = id; return nil }
func (c *workflowCard) Download(ctx context.Context, code string, opts *lpa.DownloadOptions, rpm lpa.RPMOptions) (app.InstallResult, error) {
	c.activation = code
	opts.OnProgress(lpa.DownloadStageAuthenticateClient)
	if err := opts.Confirm(ctx, &sgp22v3.ProfileInfo{ProfileFields: sgp22v3.ProfileFields{ProfileName: "Travel", ServiceProviderName: "Carrier"}, ServiceProviderMessage: &sgp22v3.LocalisedTextMessage{LanguageTag: "en", Message: "Carrier terms\nconfirm"}}, c.strong); err != nil {
		return app.InstallResult{}, err
	}
	var err error
	c.confirmation, err = opts.GetConfirmationCode(ctx)
	if err != nil {
		return app.InstallResult{}, err
	}
	return app.InstallResult{Installed: true, NotificationPending: true, ISDPAID: "01"}, lpa.ErrNotificationPending
}
func (c *workflowCard) ProcessEvent(ctx context.Context, e sgp22v3.EventEntry, opts *lpa.DownloadOptions, _ lpa.RPMOptions) ([]sgp22v3.EventEntry, app.InstallResult, error) {
	c.event = e
	return []sgp22v3.EventEntry{{Address: "next.example.com", EventID: "next"}}, app.InstallResult{}, nil
}

func TestDownloadUsesArgumentsAndReportsPendingReceipt(t *testing.T) {
	c, err := Parse([]string{"--identity", "12345678", "profile", "download",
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
	if !strings.Contains(diag.String(), `Provider message ("en"): "Carrier terms\nconfirm"`) {
		t.Fatalf("missing escaped provider message: %q", diag.String())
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
			c, err := Parse(args)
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
	c, err := Parse([]string{"--identity", "12345678", "profile", "download", "--activation-code", "LPA:1$dp.example$ID"})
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
	c, err := Parse([]string{"profile", "delete", id})
	if err != nil {
		t.Fatal(err)
	}
	card := &workflowCard{}
	if err := c.execute(t.Context(), card, strings.NewReader("no\n"), io.Discard, io.Discard); err == nil || card.deleted != "" {
		t.Fatalf("rejected deletion: %v", err)
	}
	if err := c.execute(t.Context(), card, strings.NewReader("yes\n"+id+"\n"), io.Discard, io.Discard); err != nil || card.deleted != id {
		t.Fatalf("confirmed deletion: %v", err)
	}
}

func TestFollowNestedDiscoveryEvent(t *testing.T) {
	c, err := Parse([]string{"--rsp-version", "v3", "--identity", "12345678", "discovery", "process", "root.example.com", "first", "1.2.3", "2"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	card := &workflowCard{}
	if err := c.execute(t.Context(), card, strings.NewReader(""), &out, io.Discard); err != nil || card.event.Address != "root.example.com" || card.event.EventID != "first" || card.event.SourceOID != "1.2.3" || card.event.EventType != 2 || !strings.Contains(out.String(), "next.example.com") {
		t.Fatalf("discovery event: %q %v", out.String(), err)
	}
}

type changingCard struct {
	app.Session
	attempts []string
}

func (c *changingCard) Transfer(_ context.Context, id string, opts lpa.TransferOptions) (string, error) {
	c.attempts = append(c.attempts, id)
	if len(c.attempts) == 1 {
		return "", lpa.ErrRejected
	}
	if opts.TargetTAC != "12345678" || opts.Confirm == nil {
		return "", errors.New("missing transfer options")
	}
	return "LPA:1$download.example$ORDER", nil
}

func TestTransferReportsPerProfileOutcome(t *testing.T) {
	args := []string{"--rsp-version", "v3", "--identity", "11112222", "profile", "transfer", "--target-tac", "12345678", "0123456789012345678", "0123456789012345679"}
	cmd, err := Parse(args)
	if err != nil {
		t.Fatal(err)
	}
	card := new(changingCard)
	var out, diag bytes.Buffer
	err = cmd.execute(t.Context(), card, strings.NewReader(""), &out, &diag)
	if !errors.Is(err, lpa.ErrRejected) || len(card.attempts) != 2 || out.String() != "0123456789012345679 LPA:1$download.example$ORDER\n" {
		t.Fatalf("attempts %v output %q err %v", card.attempts, out.String(), err)
	}
	if strings.Contains(diag.String(), "$ORDER") {
		t.Fatalf("diagnostics leaked activation code: %s", diag.String())
	}
}

type resetCard struct {
	app.Session
	requests []sgp22.EuiccMemoryResetRequest
}

func (c *resetCard) EID() (string, error) { return "89000000000000000000000000000001", nil }
func (c *resetCard) MemoryReset(req sgp22.EuiccMemoryResetRequest) error {
	c.requests = append(c.requests, req)
	return nil
}

func TestResetRequiresSelectedOperationsAndCardEID(t *testing.T) {
	if _, err := Parse([]string{"card", "reset"}); err == nil {
		t.Fatal("reset accepted without a selection")
	}
	card := new(resetCard)
	cmd, err := Parse([]string{"card", "reset", "--operational", "--default-address"})
	if err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{"n\n", "y\nwrong-card\n"} {
		if err := cmd.execute(t.Context(), card, strings.NewReader(answer), io.Discard, io.Discard); err == nil || len(card.requests) != 0 {
			t.Fatalf("reset after rejected confirmation: %v", err)
		}
	}
	eid, _ := card.EID()
	if err := cmd.execute(t.Context(), card, strings.NewReader("y\n"+eid+"\n"), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := sgp22.EuiccMemoryResetRequest{DeleteOperationalProfiles: true, ResetDefaultSMDPAddress: true}
	if len(card.requests) != 1 || card.requests[0] != want {
		t.Fatalf("reset selections: %+v", card.requests)
	}
}
