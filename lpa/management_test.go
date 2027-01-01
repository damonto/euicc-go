package lpa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
	"github.com/damonto/wwan-go/apdu"
)

// The card and server exchange signed list commands and results with the LPA.
// The shared download fixture implements their common authentication and notification endpoints.
type rpmFixture struct {
	*downloadFixture
	lastPackage  []byte
	executed     byte
	pending      bool
	commandError bool
}

func (f *rpmFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	if path.Base(req.URL.Path) != "authenticateClient" || f.rpmAfterInstall && !f.requestedBPP {
		return f.downloadFixture.RoundTrip(req)
	}
	defer req.Body.Close()
	var clientRequest sgp22.AuthenticateClientRequest
	if err := json.NewDecoder(req.Body).Decode(&clientRequest); err != nil {
		return nil, err
	}
	if !bytes.Equal(clientRequest.TransactionID, []byte{1}) {
		return nil, errors.New("unexpected RPM transaction")
	}
	search := children(constructed(0), value(primitive(0), []byte{42, 3}))
	list := children(constructed(4), search, value(bertlv.Application.Primitive(28), []byte{0x5a}))
	payload := children(sequence, value(primitive(0), []byte{1}), children(constructed(1), children(sequence, list)))
	if f.pending && f.executed == 0 {
		payload.Children = append(payload.Children, value(primitive(2), nil))
	}
	sign := signature()
	var err error
	f.lastPackage, err = children(constructed(68), payload, sign).Bytes()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(map[string]any{
		"header":        map[string]any{"functionExecutionStatus": map[string]string{"status": "Executed-Success"}},
		"transactionId": "01", "smdpSigned3": payload, "smdpSignature3": sign,
	})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"X-Admin-Protocol": {"gsma/rsp/v2.1.0"}, "Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(raw))}, nil
}

func (f *rpmFixture) TransmitRaw(ctx context.Context, request []byte) ([]byte, error) {
	if f.rpmAfterInstall && f.lastPackage == nil {
		return f.downloadFixture.TransmitRaw(ctx, request)
	}
	if !bytes.Equal(request, f.lastPackage) {
		return nil, errors.New("signed RPM package changed in transit")
	}
	f.executed++
	metadata := children(constructed(47), value(primitive(0), []byte{f.executed}), value(primitive(1), []byte{0, 1}), value(bertlv.Universal.Primitive(12), []byte(f.receiptAddress)))
	listResponse := children(constructed(0))
	if f.commandError {
		listResponse = value(primitive(1), []byte{127})
	}
	list := children(sequence, children(constructed(45), children(constructed(45), listResponse)))
	data := children(constructed(0), value(primitive(0), []byte{f.receiptID}), metadata, value(bertlv.Universal.Primitive(6), []byte{42, 3}), children(constructed(2), children(constructed(0), list)))
	sign := value(primitive(1), make([]byte, 64))
	f.result = children(constructed(1), data, sign)
	return children(constructed(68), children(constructed(0), data, sign)).Bytes()
}

func TestRunRPM(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		reject, pending, commandError bool
		ack                           int
		wantResults                   int
	}{
		{"pending starts a second session", false, true, false, 204, 2},
		{"rejection cancels without loading", true, false, false, 204, 0},
		{"failed command delivers signed receipt", false, false, true, 204, 1},
		{"missing acknowledgement retains receipt", false, false, false, 500, 1},
		{"failed command with missing acknowledgement", false, false, true, 500, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &rpmFixture{downloadFixture: newDownloadFixture(t), pending: tc.pending, commandError: tc.commandError}
			advertiseRPMRoots(t, f.downloadFixture)
			f.ack = tc.ack
			c := f.client()
			c.APDU, c.HTTP.Client.Transport = f, f
			code := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, MatchingID: "RPM"}
			confirmations := 0
			opts := RPMOptions{Confirm: func(_ context.Context, commands []RPMCommand) error {
				confirmations++
				if len(commands) != 1 || commands[0].Action != RPMList || commands[0].Strong {
					return errors.New("unexpected command presentation")
				}
				if tc.reject {
					return ErrRejected
				}
				if tc.pending && confirmations == 1 {
					code.SMDP.Host = "different.example"
					code.OID = "1.2.4"
				}
				return nil
			}}
			results, err := c.RunRPM(t.Context(), code, f.options().Device, opts)
			if (err != nil) != (tc.reject || tc.commandError || tc.ack != 204) || errors.Is(err, ErrNotificationPending) != (tc.ack != 204) || len(results) != tc.wantResults {
				t.Fatalf("results=%v, error=%v", results, err)
			}
			if tc.commandError || tc.ack != 204 {
				var failure *OperationError
				if !errors.As(err, &failure) || (failure.Execution != nil) != tc.commandError || errors.Is(err, ErrStateUncertain) ||
					(failure.Notification != nil) != (tc.ack != 204) {
					t.Fatalf("unexpected RPM failure: %+v", err)
				}
			}
			if confirmations != max(1, tc.wantResults) || int(f.executed) != tc.wantResults || f.notifications != tc.wantResults {
				t.Fatalf("confirmations %d, executions %d, deliveries %d", confirmations, f.executed, f.notifications)
			}
			if tc.reject && (!errors.Is(err, ErrRejected) || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonEndUserRejection})) {
				t.Fatalf("rejected: %v, cancellations %v", err, f.cancellations)
			}
			if tc.pending && (f.pinnedRequests != 1 || !slices.Equal(f.matchingIDs, []string{"RPM", ""}) || !slices.Equal(f.matchingSources, []uint64{1, 0})) {
				t.Fatalf("follow-up parameters: %v %v", f.matchingIDs, f.matchingSources)
			}
			for _, r := range results {
				if len(r.Outcomes) != 1 || (r.Outcomes[0].Code != 0) != tc.commandError {
					t.Fatalf("command outcome: %+v", r.Outcomes)
				}
			}
			if tc.ack != 204 && len(f.removed) != 0 || tc.ack == 204 && len(f.removed) != tc.wantResults {
				t.Fatalf("removed notifications: %v", f.removed)
			}
		})
	}
}

// Include a second CI so that resuming with the previous session's exact root
// produces different wire bytes from an unrestricted authentication.
func advertiseRPMRoots(t *testing.T, f *downloadFixture) {
	t.Helper()
	var info bertlv.TLV
	if err := info.UnmarshalBinary(f.info1); err != nil {
		t.Fatal(err)
	}
	keys := info.First(constructed(9))
	keys.Children = append(keys.Children, value(bertlv.Universal.Primitive(4), make([]byte, 20)))
	var err error
	f.expectedInfo1, err = info.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	keys.Children = append(keys.Children, value(bertlv.Universal.Primitive(4), bytes.Repeat([]byte{1}, 20)))
	f.info1, err = info.Bytes()
	if err != nil {
		t.Fatal(err)
	}
}

func TestDownloadStartsPendingRPM(t *testing.T) {
	for _, reject := range []bool{false, true} {
		f := &rpmFixture{downloadFixture: newDownloadFixture(t)}
		f.rpmAfterInstall = true
		advertiseRPMRoots(t, f.downloadFixture)
		c := f.client()
		c.APDU, c.HTTP.Client.Transport = f, f
		opts := RPMOptions{Confirm: func(context.Context, []RPMCommand) error {
			if reject {
				return ErrRejected
			}
			return nil
		}}
		code := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, MatchingID: "DOWNLOAD"}
		download := f.options()
		download.RPM = &opts
		result, err := c.DownloadProfile(t.Context(), code, download)
		if result == nil || result.Installation == nil || !result.RPMRequested || result.Installation.Valid() != nil || errors.Is(err, ErrFollowupRPM) != reject || errors.Is(err, ErrRejected) != reject {
			t.Fatalf("reject=%v: result=%+v error=%v", reject, result, err)
		}
		if f.pinnedRequests != 1 || !slices.Equal(f.matchingIDs, []string{"DOWNLOAD", ""}) || !slices.Equal(f.matchingSources, []uint64{1, 0}) || !reject && len(result.RPM) != 1 {
			t.Fatalf("reject=%v RPM=%v matching=%v sources=%v", reject, result.RPM, f.matchingIDs, f.matchingSources)
		}
	}
}

func TestDownloadRetriesOnlyFollowupNotification(t *testing.T) {
	for _, test := range []struct {
		name         string
		commandFails bool
	}{{"successful command", false}, {"failed command", true}} {
		t.Run(test.name, func(t *testing.T) {
			card := &rpmFixture{downloadFixture: newDownloadFixture(t), commandError: test.commandFails}
			card.rpmAfterInstall = true
			advertiseRPMRoots(t, card.downloadFixture)
			client := card.client()
			client.APDU, client.HTTP.Client.Transport = card, card
			opts := card.options()
			opts.RPM = &RPMOptions{Confirm: func(context.Context, []RPMCommand) error {
				card.ack = http.StatusServiceUnavailable
				return nil
			}}
			code := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, MatchingID: "DOWNLOAD"}
			result, err := client.DownloadProfile(t.Context(), code, opts)
			if result == nil || !result.Installed || len(result.RPM) != 1 {
				t.Fatalf("lost installation or RPM result: %+v, %v", result, err)
			}
			var failure *OperationError
			if !errors.As(err, &failure) || failure.Execution != nil || !errors.Is(err, ErrFollowupRPM) || !errors.Is(err, ErrNotificationPending) {
				t.Fatalf("follow-up failure: %v", err)
			}
			card.ack = http.StatusNoContent
			if err := client.SendNotifications(t.Context()); err != nil {
				t.Fatal(err)
			}
			remaining := failure.WithoutNotification()
			if (remaining != nil) != test.commandFails || errors.Is(remaining, ErrFollowupRPM) != test.commandFails ||
				errors.Is(remaining, ErrNotificationPending) || card.executed != 1 || card.notifications != 3 {
				t.Fatalf("remaining=%v, executions=%d, notifications=%d", remaining, card.executed, card.notifications)
			}
		})
	}
}

func TestRPMRejectsMismatchedReceipt(t *testing.T) {
	for _, test := range []struct {
		name      string
		id        byte
		recipient string
	}{
		{"transaction", 2, "dp.example"},
		{"recipient", 1, "other.example"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := &rpmFixture{downloadFixture: newDownloadFixture(t)}
			fixture.receiptID, fixture.receiptAddress = test.id, test.recipient
			client := fixture.client()
			client.APDU, client.HTTP.Client.Transport = fixture, fixture
			opts := RPMOptions{Confirm: func(context.Context, []RPMCommand) error { return nil }}
			_, err := client.RunRPM(t.Context(), nil, fixture.options().Device, opts)
			var failure *OperationError
			if !errors.As(err, &failure) || !errors.Is(failure.Execution, ErrStateUncertain) || failure.Notification != nil {
				t.Fatalf("unexpected RPM failure: %+v", err)
			}
			if fixture.executed != 1 || fixture.notifications != 0 || len(fixture.removed) != 0 || len(fixture.cancellations) != 0 {
				t.Fatalf("executed=%d notifications=%d removed=%v cancellations=%v", fixture.executed, fixture.notifications, fixture.removed, fixture.cancellations)
			}
		})
	}
}

func TestRPMFromCardDefault(t *testing.T) {
	for _, allowed := range []byte{0, 2} {
		f := &rpmFixture{downloadFixture: newDownloadFixture(t)}
		advertiseRPMRoots(t, f.downloadFixture)
		f.defaultAllowedCI = bytes.Repeat([]byte{allowed}, 20)
		c := f.client()
		c.APDU, c.HTTP.Client.Transport = f, f
		_, err := c.RunRPM(t.Context(), nil, f.options().Device, RPMOptions{Confirm: func(context.Context, []RPMCommand) error { return nil }})
		if (err != nil) != (allowed != 0) || allowed == 0 && (f.pinnedRequests != 1 || !slices.Equal(f.matchingSources, []uint64{0}) || !slices.Equal(f.matchingIDs, []string{""})) || allowed != 0 && f.challenges != 0 {
			t.Fatalf("allowed=%d err=%v source=%v matching=%v challenge=%d", allowed, err, f.matchingSources, f.matchingIDs, f.challenges)
		}
	}
}

type rpmPortFixture struct {
	*downloadFixture
	request bertlv.TLV
}

func (f *rpmPortFixture) PortConfiguration() (iso7816.MEPMode, byte, byte) {
	return iso7816.MEPB, 2, 0
}

func (f *rpmPortFixture) Transmit(ctx context.Context, req bertlv.Marshaler, response bertlv.Unmarshaler) error {
	if _, ok := req.(*sgp22v3.ProfileInfoListRequest); ok {
		return response.UnmarshalBERTLV(children(constructed(45), children(constructed(0))))
	}
	return f.downloadFixture.Transmit(ctx, req, response)
}

func (f *rpmPortFixture) TransmitRaw(ctx context.Context, request []byte) ([]byte, error) {
	if err := f.request.UnmarshalBinary(request); err != nil {
		return nil, err
	}
	return nil, apdu.StatusError{SW: 0x6a80}
}

func TestRPMPortSelectionAndLoadFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		operations []uint64
		target     bool
	}{
		{"enable on a port other than the command port", []uint64{1}, true},
		{"disable locates its own port", []uint64{2}, false},
		{"enable uses the port vacated by disable", []uint64{2, 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &rpmPortFixture{downloadFixture: newDownloadFixture(t)}
			c := f.client()
			c.APDU = f
			pkg := children(constructed(1))
			for _, op := range tc.operations {
				pkg.Children = append(pkg.Children, children(sequence, children(constructed(op), value(sgp22.TagICCID, make([]byte, 10)))))
			}
			reply := &authenticatedSession{
				rspSession: rspSession{
					client: c, address: &url.URL{Scheme: "https", Host: "dp.example"},
					id: []byte{1}, serverCaps: sgp22.CapabilityBits{true, true},
				},
				operation: rpmAuthorization{signedPayload: signedPayload{
					signed: children(sequence, value(primitive(0), []byte{1}), pkg), signature: signature(),
				}},
			}
			opts := RPMOptions{TargetPort: new(byte(2)), Confirm: func(context.Context, []RPMCommand) error { return nil }}
			_, _, err := reply.executeRPM(t.Context(), opts)
			if !apdu.IsStatus(err, 0x6a80) || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22v3.CancelSessionReasonLoadRPMPackageError}) {
				t.Fatalf("load failed with %v, cancellations %v", err, f.cancellations)
			}
			port := f.request.First(bertlv.Universal.Primitive(2))
			if tc.target && (port == nil || !bytes.Equal(port.Value, []byte{2})) || !tc.target && port != nil {
				t.Fatalf("target port %v", port)
			}
		})
	}
}
