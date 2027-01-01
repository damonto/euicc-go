package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

type workflowCard struct {
	app.Session
	deleted, confirmation string
	activation            *lpa.ActivationCode
	receipt               *sgp22.LoadBoundProfilePackageResponse
	event                 sgp22.EventEntry
	strong                bool
}

func (c *workflowCard) Delete(ctx context.Context, id string) error { c.deleted = id; return nil }
func (c *workflowCard) Download(ctx context.Context, code *lpa.ActivationCode, opts *lpa.DownloadOptions) (*lpa.ProfileResult, error) {
	c.activation = code
	opts.OnProgress(lpa.DownloadStageAuthenticateClient)
	if err := opts.Confirm(ctx, &sgp22.ProfileInfo{ProfileName: "Travel", ServiceProviderName: "Carrier", V3: sgp22.ProfileV3Fields{ServiceProviderMessage: &sgp22.LocalisedTextMessage{LanguageTag: "en", Message: "Carrier terms\nconfirm"}}}, c.strong); err != nil {
		return nil, err
	}
	var err error
	c.confirmation, err = opts.GetConfirmationCode(ctx)
	if err != nil {
		return nil, err
	}
	return &lpa.ProfileResult{Installed: true, Installation: c.receipt}, &lpa.OperationError{Notification: errors.New("recipient offline")}
}
func (c *workflowCard) ProcessEvent(ctx context.Context, e sgp22.EventEntry, opts *lpa.DownloadOptions) (*lpa.ProfileResult, error) {
	c.event = e
	return &lpa.ProfileResult{Events: []sgp22.EventEntry{{Address: "next.example.com", EventID: "next"}}}, nil
}

func TestDownloadUsesArgumentsAndReportsPendingReceipt(t *testing.T) {
	c, err := Parse([]string{"--identity", "12345678", "profile", "download",
		"--smdp", "dp.example", "--activation-code", "SECRET-ID", "--confirmation-code", "secret-operator-code"})
	if err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	constructed, primitive := bertlv.ContextSpecific.Constructed, bertlv.ContextSpecific.Primitive
	notification := bertlv.NewChildren(constructed(47),
		bertlv.NewValue(primitive(0), []byte{1}),
		bertlv.NewValue(primitive(1), []byte{4, 0x80}),
		bertlv.NewValue(bertlv.Universal.Primitive(12), []byte("dp.example")))
	success := bertlv.NewChildren(constructed(0), bertlv.NewValue(sgp22.TagISDPAID, []byte{1, 2, 3, 4, 5}))
	data := bertlv.NewChildren(constructed(39), bertlv.NewValue(primitive(0), []byte{1}), notification,
		bertlv.NewValue(bertlv.Universal.Primitive(6), []byte{42, 3}), bertlv.NewChildren(constructed(2), success))
	card := &workflowCard{receipt: new(sgp22.LoadBoundProfilePackageResponse)}
	if err := card.receipt.UnmarshalBERTLV(bertlv.NewChildren(constructed(55), data, bertlv.NewValue(bertlv.Application.Primitive(55), make([]byte, 64)))); err != nil {
		t.Fatal(err)
	}
	err = c.execute(t.Context(), card, strings.NewReader("y\n"), &out, &diag)
	if !errors.Is(err, lpa.ErrNotificationPending) || card.activation == nil || card.activation.SMDP.Host != "dp.example" ||
		card.activation.MatchingID != "SECRET-ID" || card.confirmation != "secret-operator-code" {
		t.Fatalf("download arguments or receipt error: %v", err)
	}
	var result profileReport
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || !result.Installed || result.ISDPAID != "0102030405" || !result.NotificationPending {
		t.Fatalf("installation result %q", out.String())
	}
	if !strings.Contains(diag.String(), "notification send") || !strings.Contains(diag.String(), "Travel from Carrier") {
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
			var out bytes.Buffer
			err = c.execute(t.Context(), &workflowCard{strong: tc.strong}, strings.NewReader(tc.input), &out, io.Discard)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.want != lpa.ErrNotificationPending && out.Len() != 0 {
				t.Fatalf("unexpected result after failed consent: %q", &out)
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
	if err := c.execute(t.Context(), card, strings.NewReader(""), &out, io.Discard); err != nil || card.event.Address != "root.example.com" || card.event.EventID != "first" || card.event.SourceOID != "1.2.3" || card.event.EventType != sgp22.EventRPM {
		t.Fatalf("discovery event: %q %v", out.String(), err)
	}
	var events []sgp22.EventEntry
	if err := json.Unmarshal(out.Bytes(), &events); err != nil || len(events) != 1 || events[0].Address != "next.example.com" || events[0].EventID != "next" {
		t.Fatalf("nested events: %s", out.String())
	}
}

type changingCard struct {
	app.Session
	attempts    []string
	cancel      context.CancelFunc
	transferErr error
}

func (c *changingCard) Transfer(_ context.Context, id string, opts lpa.TransferOptions) (string, error) {
	c.attempts = append(c.attempts, id)
	if len(c.attempts) == 1 {
		return "", lpa.ErrRejected
	}
	if opts.TargetTAC != "12345678" || opts.Confirm == nil {
		return "", errors.New("missing transfer options")
	}
	if c.cancel != nil {
		c.cancel()
	}
	if c.transferErr != nil {
		return "", c.transferErr
	}
	return "LPA:1$download.example$ORDER", nil
}

func testTransferCommand(t *testing.T) Command {
	t.Helper()
	cmd, err := Parse([]string{
		"--rsp-version", "v3", "--identity", "11112222", "profile", "transfer", "--target-tac", "12345678",
		"0123456789012345678", "0123456789012345679", "0123456789012345680",
	})
	if err != nil {
		t.Fatal(err)
	}
	return cmd
}

func TestTransferReportsPerProfileOutcome(t *testing.T) {
	cmd := testTransferCommand(t)
	card := new(changingCard)
	var out, diag bytes.Buffer
	err := cmd.execute(t.Context(), card, strings.NewReader(""), &out, &diag)
	if !errors.Is(err, lpa.ErrRejected) || len(card.attempts) != 3 {
		t.Fatalf("attempts %v output %q err %v", card.attempts, out.String(), err)
	}
	var results []transferResult
	if err := json.Unmarshal(out.Bytes(), &results); err != nil || len(results) != 2 {
		t.Fatalf("transfer result %q: %v", out.String(), err)
	}
	for index, result := range results {
		if result.ICCID != card.attempts[index+1] || result.ActivationCode != "LPA:1$download.example$ORDER" {
			t.Fatalf("unexpected transfer result: %+v", result)
		}
	}
	if strings.Contains(diag.String(), "$ORDER") {
		t.Fatalf("diagnostics leaked activation code: %s", diag.String())
	}
}

func TestTransferFinishesArrayOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	card := &changingCard{cancel: cancel}
	cmd := testTransferCommand(t)
	var out bytes.Buffer
	err := cmd.execute(ctx, card, strings.NewReader(""), &out, io.Discard)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, lpa.ErrRejected) || len(card.attempts) != 2 {
		t.Fatalf("attempted %v, error %v", card.attempts, err)
	}
	var entries []transferResult
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil || len(entries) != 1 || entries[0].ICCID != cmd.transferIDs[1] || entries[0].ActivationCode == "" {
		t.Fatalf("incomplete transfer result: %s", out.String())
	}
}

func TestCanceledTransferReportsCauseOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	card := &changingCard{cancel: cancel, transferErr: errors.Join(lpa.ErrPostponed, context.Canceled)}
	cmd := testTransferCommand(t)
	var out bytes.Buffer
	err := cmd.execute(ctx, card, strings.NewReader(""), &out, io.Discard)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, lpa.ErrPostponed) || !errors.Is(err, lpa.ErrRejected) {
		t.Fatalf("transfer lost a cause: %v", err)
	}
	if strings.Count(err.Error(), context.Canceled.Error()) != 1 || !strings.Contains(err.Error(), cmd.transferIDs[1]) || out.String() != "[]\n" {
		t.Fatalf("transfer output %q, error %v", out.String(), err)
	}
}

func TestTransferStopsOnBrokenPipe(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	go func() {
		var first [1]byte
		reader.Read(first[:])
		reader.CloseWithError(io.ErrClosedPipe)
	}()
	card := new(changingCard)
	cmd := testTransferCommand(t)
	err := cmd.execute(t.Context(), card, strings.NewReader(""), writer, io.Discard)
	if !errors.Is(err, io.ErrClosedPipe) || !errors.Is(err, lpa.ErrRejected) || len(card.attempts) != 2 {
		t.Fatalf("attempted %v, error %v", card.attempts, err)
	}
}

type partialRPMCard struct {
	app.Session
	results []lpa.RPMResult
	err     error
}

func (card partialRPMCard) RunRPM(context.Context, *lpa.ActivationCode, lpa.DeviceInfo, lpa.RPMOptions) ([]lpa.RPMResult, error) {
	return card.results, card.err
}

func TestPartialRPMReport(t *testing.T) {
	const iccid = "0123456789012345678"
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("command failed")
	card := partialRPMCard{err: failure, results: []lpa.RPMResult{{
		Commands: []lpa.RPMCommand{{Action: lpa.RPMList}, {Action: lpa.RPMDisable, ICCID: iccid}, {Action: lpa.RPMList}},
		Outcomes: []lpa.RPMOutcome{
			{Action: lpa.RPMList, Profiles: []*sgp22.ProfileInfo{{ICCID: id}}},
			{Action: lpa.RPMDisable, ICCID: iccid, Code: 2},
		},
	}}}
	var out bytes.Buffer
	cmd := Command{name: cmdRpmRun}
	if err := cmd.execute(t.Context(), card, strings.NewReader(""), &out, io.Discard); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	var report struct {
		RPM []rpmPackage `json:"rpm"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || len(report.RPM) != 1 || report.RPM[0].CommandCount != 3 || len(report.RPM[0].Outcomes) != 2 {
		t.Fatalf("partial RPM report: %s", out.String())
	}
	list, disable := report.RPM[0].Outcomes[0], report.RPM[0].Outcomes[1]
	if list.Action != lpa.RPMList || len(list.ProfileICCIDs) != 1 || list.ProfileICCIDs[0] != iccid || disable.Action != lpa.RPMDisable || disable.ICCID != iccid || disable.Code != 2 {
		t.Fatalf("RPM outcomes: %s", out.String())
	}
	reader, writer := io.Pipe()
	reader.CloseWithError(io.ErrClosedPipe)
	defer writer.Close()
	err = cmd.execute(t.Context(), card, strings.NewReader(""), writer, io.Discard)
	if !errors.Is(err, failure) || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("lost command or output error: %v", err)
	}
}

type resetCard struct {
	app.Session
	requests []sgp22.EuiccMemoryResetRequest
}

func (c *resetCard) EID(context.Context) (string, error) {
	return "89000000000000000000000000000001", nil
}
func (c *resetCard) MemoryReset(ctx context.Context, req sgp22.EuiccMemoryResetRequest) error {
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
	eid, _ := card.EID(t.Context())
	if err := cmd.execute(t.Context(), card, strings.NewReader("y\n"+eid+"\n"), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := sgp22.EuiccMemoryResetRequest{DeleteOperationalProfiles: true, ResetDefaultSMDPAddress: true}
	if len(card.requests) != 1 || card.requests[0] != want {
		t.Fatalf("reset selections: %+v", card.requests)
	}
}
