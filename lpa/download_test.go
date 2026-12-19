package lpa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	rsphttp "github.com/damonto/euicc-go/http"
	sgp22 "github.com/damonto/euicc-go/v2"
)

// Simulate card decisions and server replies. The card and HTTP transport are
// the test boundaries, so the real message codecs and state machine run here.
type downloadFixture struct {
	t                 *testing.T
	confirmErr        error
	ack               int
	installationFails bool
	changePolicy      bool
	serverMismatch    bool
	bppIDMismatch     bool
	cardPrepareFails  bool
	cascade           bool
	info1             []byte
	metadata          *bertlv.TLV
	result            *bertlv.TLV
	challenges        int
	segments          int
	removed           []sgp22.SequenceNumber
	cancellations     []sgp22.CancelSessionReason
	prepareCode       string
	matchingIDs       []string
	notifications     int
	requestedBPP      bool
}

var (
	sequence    = bertlv.Universal.Constructed(16)
	value       = bertlv.NewValue
	children    = bertlv.NewChildren
	primitive   = bertlv.ContextSpecific.Primitive
	constructed = bertlv.ContextSpecific.Constructed
)

func signature() *bertlv.TLV { return value(bertlv.Application.Primitive(55), make([]byte, 64)) }

func newDownloadFixture(t *testing.T) *downloadFixture {
	t.Helper()
	meta := children(constructed(37), value(sgp22.TagICCID, make([]byte, 10)),
		value(sgp22.TagServiceProviderName, []byte("Operator")), value(sgp22.TagProfileName, []byte("Travel")))
	// Long-form BER length and an unmodelled field make re-encoding detectable.
	info1 := []byte{0xbf, 0x20, 0x81, 12, 0x82, 3, 2, 5, 0, 0xa9, 0, 0xaa, 0, 0x8b, 1, 1}
	return &downloadFixture{t: t, metadata: meta, info1: info1, ack: 204}
}

func (f *downloadFixture) packageForCard() *bertlv.TLV {
	meta := f.metadata.Clone()
	if f.changePolicy {
		meta.Children = append(meta.Children, value(sgp22.TagProfilePolicyRules, []byte{5, 0x20}))
	}
	data, err := meta.Bytes()
	if err != nil {
		f.t.Fatal(err)
	}
	return children(constructed(54),
		children(constructed(35), value(primitive(0), []byte{1})),
		children(constructed(0), value(primitive(7), []byte{1})),
		children(constructed(1), value(primitive(8), append(data, make([]byte, 8)...))),
		children(constructed(3), value(primitive(6), []byte{1})))
}

func (f *downloadFixture) TransmitRaw(segment []byte) ([]byte, error) {
	f.segments++
	if segment[0] != 0x86 {
		return nil, nil
	}
	metadata := children(constructed(47), value(primitive(0), []byte{7}), value(primitive(1), []byte{7, 0x80}), value(bertlv.Universal.Primitive(12), []byte("dp.example")), value(sgp22.TagICCID, make([]byte, 10)))
	choice := children(constructed(0), value(bertlv.Application.Primitive(15), make([]byte, 5)), value(bertlv.Universal.Primitive(4), nil))
	if f.installationFails {
		choice = children(constructed(1), value(primitive(0), []byte{5}), value(primitive(1), []byte{10}))
	}
	data := children(constructed(39), value(primitive(0), []byte{1}), metadata, value(bertlv.Universal.Primitive(6), []byte{42, 3}), children(constructed(2), choice))
	f.result = children(constructed(55), data, signature())
	return f.result.Bytes()
}

func (f *downloadFixture) Transmit(request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	var reply *bertlv.TLV
	signed := children(sequence, value(primitive(0), []byte{1}))
	switch req := request.(type) {
	case *sgp22.GetEuiccChallengeRequest:
		f.challenges++
		reply = children(constructed(46), value(primitive(0), make([]byte, 16)))
	case *sgp22.GetEuiccInfoRequest:
		return response.(sgp22.ResponseAPDUUnmarshaler).UnmarshalResponseAPDU(f.info1)
	case *sgp22.AuthenticateServerRequest:
		f.matchingIDs = append(f.matchingIDs, string(req.MatchingID))
		reply = children(constructed(56), children(constructed(0), signed, signature(), children(sequence), children(sequence)))
	case *sgp22.PrepareDownloadRequest:
		f.prepareCode = string(req.ConfirmationCode)
		reply = children(constructed(33), children(constructed(0), signed, signature()))
		if f.cardPrepareFails {
			reply = children(constructed(33), children(constructed(1), value(primitive(0), []byte{1}), value(primitive(1), []byte{2})))
		}
	case *sgp22.CancelSessionRequest:
		f.cancellations = append(f.cancellations, req.Reason)
		reply = children(constructed(65), children(constructed(0), signed, signature()))
	case *sgp22.RetrieveNotificationsListRequest:
		reply = children(constructed(43), children(constructed(0), f.result))
	case *sgp22.NotificationSentRequest:
		f.removed = append(f.removed, req.SequenceNumber)
		reply = children(constructed(48), value(primitive(0), []byte{0}))
	default:
		return fmt.Errorf("unexpected card operation %T", request)
	}
	return response.UnmarshalBERTLV(reply)
}

func (f *downloadFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	status := http.StatusOK
	var body bytes.Buffer
	reply := map[string]any{"transactionId": "01", "header": map[string]any{"functionExecutionStatus": map[string]string{"status": "Executed-Success"}}}
	switch path.Base(req.URL.Path) {
	case "initiateAuthentication":
		var request sgp22.ES9InitiateAuthenticationRequest
		if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
			return nil, err
		}
		if !bytes.Equal(request.Info1, f.info1) {
			return nil, errors.New("euiccInfo1 changed in transit")
		}
		host := req.URL.Host
		if f.serverMismatch {
			host = "different.example"
		}
		reply["serverSigned1"] = children(sequence, value(primitive(0), []byte{1}), value(primitive(1), make([]byte, 16)), value(primitive(3), []byte(host)), value(primitive(4), make([]byte, 16)))
		reply["serverSignature1"] = signature()
		reply["euiccCiPKIdToBeUsed"] = value(bertlv.Universal.Primitive(4), make([]byte, 20))
		reply["serverCertificate"] = children(sequence)
	case "authenticateClient":
		if f.cascade && req.URL.Host != "dp.example" {
			next, id := "alt.example", "ALT"
			if req.URL.Host == "alt.example" {
				next, id = "dp.example", "DOWNLOAD"
			}
			reply["eventEntries"] = []sgp22.EventEntry{{EventID: id, Address: next}}
			break
		}
		reply["smdpSigned2"] = children(sequence, value(primitive(0), []byte{1}), value(bertlv.Universal.Primitive(1), []byte{0}))
		reply["smdpSignature2"] = signature()
		reply["smdpCertificate"] = children(sequence)
		reply["profileMetadata"] = f.metadata
	case "getBoundProfilePackage":
		f.requestedBPP = true
		if f.bppIDMismatch {
			reply["transactionId"] = "02"
		}
		reply["boundProfilePackage"] = f.packageForCard()
	case "cancelSession":
	case "handleNotification":
		f.notifications++
		status = f.ack
		var message sgp22.ES9HandleNotificationRequest
		if err := json.NewDecoder(req.Body).Decode(&message); err != nil {
			return nil, err
		}
		received, err := message.PendingNotification.Bytes()
		if err != nil {
			return nil, err
		}
		expected, err := f.result.Bytes()
		if err != nil || !bytes.Equal(expected, received) {
			return nil, errors.New("signed result changed in transit")
		}
	default:
		return nil, fmt.Errorf("unexpected HTTP request %s", req.URL.Path)
	}
	if status != 204 {
		if err := json.NewEncoder(&body).Encode(reply); err != nil {
			return nil, err
		}
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(&body)}, nil
}

func (f *downloadFixture) client() *Client {
	return &Client{APDU: f, HTTP: &rsphttp.Client{Client: &http.Client{Transport: f}}}
}

func (f *downloadFixture) options() *DownloadOptions {
	return &DownloadOptions{Device: DeviceInfo{TAC: "35693803"}, GetConfirmationCode: func(context.Context) (string, error) { return "1234", nil }}
}

func (f *downloadFixture) download() (*sgp22.LoadBoundProfilePackageResponse, error) {
	opts := f.options()
	if f.confirmErr != nil {
		opts.Confirm = func(context.Context, *sgp22.ProfileInfo, bool) error { return f.confirmErr }
	}
	return f.client().DownloadProfile(context.Background(), &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, ConfirmationCodeRequired: true}, opts)
}

func TestInstallationResultDelivery(t *testing.T) {
	for _, failed := range []bool{false, true} {
		for _, ack := range []int{204, 200} {
			t.Run(fmt.Sprintf("failed=%v/ack=%d", failed, ack), func(t *testing.T) {
				f := newDownloadFixture(t)
				f.installationFails = failed
				f.ack = ack
				result, err := f.download()
				var cardErr *sgp22.LoadBoundProfilePackageError
				if result == nil || errors.As(err, &cardErr) != failed || errors.Is(err, ErrNotificationPending) != (ack != 204) || (err == nil) != (ack == 204 && !failed) {
					t.Fatalf("result=%v err=%v", result, err)
				}
				if f.prepareCode != "1234" || f.notifications != 1 || len(f.cancellations) != 0 {
					t.Fatalf("code obtained=%v notifications=%d cancellations=%v", f.prepareCode != "", f.notifications, f.cancellations)
				}
				if (ack == 204 && !slices.Equal(f.removed, []sgp22.SequenceNumber{7})) || (ack != 204 && len(f.removed) != 0) {
					t.Fatalf("removed=%v", f.removed)
				}
			})
		}
	}
}

func TestDownloadStopsBeforeInstallation(t *testing.T) {
	for _, test := range []struct {
		name      string
		configure func(*downloadFixture)
		reason    []sgp22.CancelSessionReason
	}{
		{"reject", func(f *downloadFixture) { f.confirmErr = ErrRejected }, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonEndUserRejection}},
		{"postpone", func(f *downloadFixture) { f.confirmErr = ErrPostponed }, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonPostponed}},
		{"changed policy", func(f *downloadFixture) { f.changePolicy = true }, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonPPRNotAllowed}},
		{"card declined preparation", func(f *downloadFixture) { f.cardPrepareFails = true }, nil},
		{"BPP transaction mismatch", func(f *downloadFixture) { f.bppIDMismatch = true }, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonUndefined}},
		{"signed address mismatch", func(f *downloadFixture) { f.serverMismatch = true }, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newDownloadFixture(t)
			test.configure(f)
			result, err := f.download()
			if err == nil || result != nil || f.segments != 0 || !slices.Equal(f.cancellations, test.reason) {
				t.Fatalf("result=%v err=%v segments=%d cancellations=%v", result, err, f.segments, f.cancellations)
			}
			if f.cardPrepareFails && f.requestedBPP {
				t.Error("requested BPP after card error")
			}
			if f.serverMismatch && len(f.matchingIDs) != 0 {
				t.Error("sent mismatched address to card")
			}
		})
	}
}

func TestCascadedEventProcessing(t *testing.T) {
	f := newDownloadFixture(t)
	f.cascade = true
	client := f.client()
	ctx := t.Context()
	opts := f.options()
	entries, err := client.Discovery(ctx, &url.URL{Scheme: "https", Host: "root.example"}, opts.Device, "")
	if err != nil || len(entries) != 1 {
		t.Fatalf("root entries=%v err=%v", entries, err)
	}
	entries, result, err := client.ProcessEvent(ctx, *entries[0], opts)
	if err != nil || result != nil || len(entries) != 1 || f.requestedBPP {
		t.Fatalf("cascade entries=%v result=%v err=%v", entries, result, err)
	}
	entries, result, err = client.ProcessEvent(ctx, *entries[0], opts)
	if err != nil || result == nil || entries != nil || !slices.Equal(f.matchingIDs, []string{"", "ALT", "DOWNLOAD"}) {
		t.Fatalf("matching IDs=%v err=%v", f.matchingIDs, err)
	}
}

func TestDownloadRetainsConfirmedServer(t *testing.T) {
	f := newDownloadFixture(t)
	code := ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}}
	opts := f.options()
	opts.Confirm = func(context.Context, *sgp22.ProfileInfo, bool) error {
		code.SMDP.Host = "next.example"
		return nil
	}
	if _, err := f.client().DownloadProfile(context.Background(), &code, opts); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadWithoutInteractionHooks(t *testing.T) {
	for _, required := range []bool{false, true} {
		f := newDownloadFixture(t)
		code := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, ConfirmationCodeRequired: required}
		result, err := f.client().DownloadProfile(t.Context(), code, &DownloadOptions{Device: DeviceInfo{TAC: "35693803"}})
		if required {
			if err == nil || result != nil || f.requestedBPP || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonPostponed}) {
				t.Fatalf("required operator code: result=%v err=%v", result, err)
			}
		} else if err != nil || result == nil {
			t.Fatalf("download without operator code: result=%v err=%v", result, err)
		}
	}
}

func TestConfirmUsesCallerContext(t *testing.T) {
	f := newDownloadFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := f.options()
	opts.Confirm = func(hookCtx context.Context, _ *sgp22.ProfileInfo, _ bool) error {
		if _, ok := hookCtx.Deadline(); ok {
			t.Fatal("unexpected library-imposed deadline")
		}
		cancel()
		return nil
	}
	_, err := f.client().DownloadProfile(ctx, &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}}, opts)
	if !errors.Is(err, context.Canceled) || f.requestedBPP || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonPostponed}) {
		t.Fatalf("err=%v cancellations=%v", err, f.cancellations)
	}
}

func TestOnProgressCancellation(t *testing.T) {
	for _, stage := range []DownloadStage{DownloadStageAuthenticateClient, DownloadStagePrepareDownload, DownloadStageInstall} {
		t.Run(string(stage), func(t *testing.T) {
			f := newDownloadFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			opts := f.options()
			opts.OnProgress = func(current DownloadStage) {
				if current == stage {
					cancel()
				}
			}
			code := &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, ConfirmationCodeRequired: true}
			result, err := f.client().DownloadProfile(ctx, code, opts)
			if result != nil || !errors.Is(err, context.Canceled) || f.segments != 0 {
				t.Fatalf("result=%v err=%v segments=%d", result, err, f.segments)
			}
			if stage == DownloadStageAuthenticateClient {
				if f.challenges != 0 || len(f.cancellations) != 0 {
					t.Fatalf("challenges=%d cancellations=%v", f.challenges, f.cancellations)
				}
				return
			}
			if !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonPostponed}) {
				t.Fatalf("cancellations=%v", f.cancellations)
			}
			if stage == DownloadStagePrepareDownload && (f.prepareCode != "" || f.requestedBPP) {
				t.Error("download preparation continued after cancellation")
			}
		})
	}
}

func TestProcessEventOnProgressCancellation(t *testing.T) {
	f := newDownloadFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := f.options()
	opts.OnProgress = func(DownloadStage) { cancel() }
	_, _, err := f.client().ProcessEvent(ctx, sgp22.EventEntry{Address: "dp.example", EventID: "event"}, opts)
	if !errors.Is(err, context.Canceled) || f.challenges != 0 {
		t.Fatalf("err=%v challenges=%d", err, f.challenges)
	}
}

func TestPrepareDownloadTransactionMismatch(t *testing.T) {
	f := newDownloadFixture(t)
	f.bppIDMismatch = true
	request := &sgp22.PrepareDownloadRequest{TransactionID: []byte{1}}
	pkg, err := f.client().PrepareDownload(&url.URL{Scheme: "https", Host: "dp.example"}, request)
	if pkg != nil || !errors.Is(err, errBPPTransactionMismatch) {
		t.Fatalf("pkg=%v err=%v", pkg, err)
	}
}
