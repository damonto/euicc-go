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
	"github.com/damonto/euicc-go/sgp22"
	sgp22v2 "github.com/damonto/euicc-go/sgp22/v2"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// Simulate card decisions and server replies. The card and HTTP transport are
// the test boundaries, so the real message codecs and state machine run here.
type downloadFixture struct {
	t                  *testing.T
	confirmErr         error
	ack                int
	installationFails  bool
	changePolicy       bool
	addBoundProxy      bool
	serverMismatch     bool
	bppIDMismatch      bool
	cancelBPP          context.CancelFunc
	receiptID          byte
	receiptAddress     string
	cardPrepareFails   bool
	eventType          byte
	cascade            bool
	signatureError     bool
	eventTxMismatch    bool
	lacksEventSigning  bool
	pinnedRequests     int
	expectedInfo1      []byte
	rpmAfterInstall    bool
	defaultAllowedCI   []byte
	matchingSources    []uint64
	unsignedEvent      bool
	editEventReply     func(map[string]any)
	editInitiateReply  func(map[string]any)
	info2              []byte
	info2Reads         int
	initRequests       int
	version            Version
	serverVersion      Version
	omitStapling       bool
	omitServerCaps     bool
	serverCapabilities []byte
	cancelReports      int
	emptyAuthReply     bool
	badSignature       bool
	unexpectedCRL      bool
	badSigned2DER      bool
	authAPDU           *bertlv.TLV
	info1              []byte
	metadata           *bertlv.TLV
	result             *bertlv.TLV
	challenges         int
	segments           int
	removed            []sgp22.SequenceNumber
	cancellations      []sgp22.CancelSessionReason
	prepareCode        string
	matchingIDs        []string
	notifications      int
	requestedBPP       bool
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
	// Advertise distinct signing keys for servers using either CI list.
	info1 := []byte{0xbf, 0x20, 0x81, 69, 0x82, 3, 2, 1, 0, 0xa9, 0, 0xaa, 22, 4, 20}
	info1 = append(info1, bytes.Repeat([]byte{2}, 20)...)
	info1 = append(info1, 0xb1, 22, 4, 20)
	info1 = append(info1, make([]byte, 20)...)
	info1 = append(info1, 0x88, 4, 0, 0x28, 0x11, 0x61, 0x93, 3, 3, 1, 0, 0x8b, 1, 1)
	return &downloadFixture{t: t, metadata: meta, info1: info1, ack: 204, version: V3, serverVersion: V3, receiptID: 1, receiptAddress: "dp.example"}
}

func (f *downloadFixture) packageForCard() *bertlv.TLV {
	meta := f.metadata.Clone()
	if f.addBoundProxy {
		meta.Children = append(meta.Children, children(constructed(28)))
	}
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

func (f *downloadFixture) TransmitRaw(ctx context.Context, segment []byte) ([]byte, error) {
	f.segments++
	if segment[0] != 0x86 {
		return nil, nil
	}
	metadata := children(constructed(47), value(primitive(0), []byte{7}), value(primitive(1), []byte{7, 0x80}), value(bertlv.Universal.Primitive(12), []byte(f.receiptAddress)), value(sgp22.TagICCID, make([]byte, 10)))
	choice := children(constructed(0), value(bertlv.Application.Primitive(15), make([]byte, 5)), value(bertlv.Universal.Primitive(4), nil))
	if f.installationFails {
		choice = children(constructed(1), value(primitive(0), []byte{5}), value(primitive(1), []byte{10}))
	}
	data := children(constructed(39), value(primitive(0), []byte{f.receiptID}), metadata, value(bertlv.Universal.Primitive(6), []byte{42, 3}), children(constructed(2), choice))
	f.result = children(constructed(55), data, signature())
	return f.result.Bytes()
}

func (f *downloadFixture) Transmit(ctx context.Context, request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var reply *bertlv.TLV
	signed := children(sequence, value(primitive(0), []byte{1}))
	switch req := request.(type) {
	case *sgp22v3.EuiccConfiguredAddressesRequest:
		reply = children(constructed(60), value(primitive(0), []byte("dp.example")), value(primitive(1), nil))
		if f.defaultAllowedCI != nil {
			reply.Children = append(reply.Children, value(primitive(3), f.defaultAllowedCI))
		}
	case *sgp22.GetEuiccChallengeRequest:
		f.challenges++
		reply = children(constructed(46), value(primitive(0), make([]byte, 16)))
	case *sgp22.GetEuiccInfoRequest:
		if req.Version == sgp22.EuiccInfoVersion2 {
			f.info2Reads++
			return response.(sgp22.ResponseAPDUUnmarshaler).UnmarshalResponseAPDU(f.info2)
		}
		return response.(sgp22.ResponseAPDUUnmarshaler).UnmarshalResponseAPDU(f.info1)
	case *sgp22v2.AuthenticateServerRequest, *sgp22v3.AuthenticateServerRequest:
		if _, v2 := request.(*sgp22v2.AuthenticateServerRequest); v2 != (f.version == V2) {
			return fmt.Errorf("unexpected %T for client version %d", request, f.version)
		}
		wire, err := request.MarshalBERTLV()
		if err != nil {
			return err
		}
		f.authAPDU = wire
		ctx := wire.First(constructed(0))
		var matchingID string
		if id := ctx.First(primitive(0)); id != nil {
			matchingID = string(id.Value)
		}
		f.matchingIDs = append(f.matchingIDs, matchingID)
		if source := ctx.First(constructed(3)); source != nil && len(source.Children) == 1 {
			f.matchingSources = append(f.matchingSources, source.Children[0].Tag.Value())
		}
		reply = children(constructed(56), children(constructed(0), signed, signature(), children(sequence), children(sequence)))
	case *sgp22v3.VerifySmdsResponseRequest:
		if f.signatureError {
			reply = children(constructed(69), value(primitive(1), []byte{2}))
			break
		}
		reply = children(constructed(69), value(primitive(0), nil))
	case *prepareDownloadRequest:
		f.prepareCode = string(req.ConfirmationCode)
		reply = children(constructed(33), children(constructed(0), signed, signature()))
		if f.cardPrepareFails {
			reply = children(constructed(33), children(constructed(1), value(primitive(0), []byte{1}), value(bertlv.Universal.Primitive(2), []byte{2})))
		}
	case *sgp22.CancelSessionRequest:
		f.cancellations = append(f.cancellations, req.Reason)
		reply = children(constructed(65), children(constructed(0), signed, signature()))
	case *sgp22v3.RetrieveNotificationsListRequest:
		reply = children(constructed(43), children(constructed(0), f.result))
	case *sgp22.NotificationSentRequest:
		f.removed = append(f.removed, req.SequenceNumber)
		reply = children(constructed(48), value(primitive(0), []byte{0}))
	default:
		return fmt.Errorf("unexpected card operation %T", request)
	}
	return response.UnmarshalBERTLV(reply)
}

func (f *downloadFixture) checkInitiateAuthentication(body io.Reader) error {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	var request struct {
		sgp22.InitiateAuthenticationRequest
		Capability json.RawMessage `json:"lpaRspCapability"`
	}
	if err := dec.Decode(&request); err != nil {
		return err
	}
	if len(request.Challenge) != 16 || request.Address == "" {
		return errors.New("missing challenge or server address")
	}
	if f.version == V2 {
		// A v2 request must omit lpaRspCapability entirely, even when null.
		if len(request.Capability) != 0 {
			return errors.New("unexpected LPA capability in v2 initiateAuthentication")
		}
	} else {
		var capability bertlv.TLV
		if err := json.Unmarshal(request.Capability, &capability); err != nil {
			return err
		}
		if !hasTag(&capability, primitive(5)) || !bytes.Equal(capability.Value, []byte{2, 0xc4}) {
			return errors.New("missing or invalid LPA capability in v3 initiateAuthentication")
		}
	}
	info1 := request.Info1
	if f.expectedInfo1 != nil && bytes.Equal(info1, f.expectedInfo1) {
		f.pinnedRequests++
	} else if !bytes.Equal(info1, f.info1) {
		return errors.New("euiccInfo1 changed in transit")
	}
	return nil
}

func (f *downloadFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	status := http.StatusOK
	var body bytes.Buffer
	reply := map[string]any{"transactionId": "01", "header": map[string]any{"functionExecutionStatus": map[string]string{"status": "Executed-Success"}}}
	switch path.Base(req.URL.Path) {
	case "initiateAuthentication":
		f.initRequests++
		if err := f.checkInitiateAuthentication(req.Body); err != nil {
			return nil, err
		}
		host := req.URL.Host
		if f.serverMismatch {
			host = "different.example"
		}
		serverCaps := []byte{6, 0xc0}
		if f.lacksEventSigning {
			serverCaps = []byte{7, 0x80}
		}
		if f.serverCapabilities != nil {
			serverCaps = f.serverCapabilities
		}
		signed1 := children(sequence, value(primitive(0), []byte{1}), value(primitive(1), make([]byte, 16)), value(primitive(3), []byte(host)), value(primitive(4), make([]byte, 16)))
		reply["serverSigned1"] = signed1
		reply["serverSignature1"] = signature()
		if f.badSignature {
			reply["serverSignature1"] = value(bertlv.Application.Primitive(55), []byte{0})
		}
		if f.serverVersion == V2 {
			reply["euiccCiPKIdToBeUsed"] = value(bertlv.Universal.Primitive(4), bytes.Repeat([]byte{2}, 20))
		} else {
			stapled := byte(0xff)
			if f.omitStapling {
				stapled = 0
			}
			signed1.Children = append(signed1.Children, children(constructed(5), value(primitive(0), []byte{3, 1, 0}), value(primitive(1), []byte{stapled}), value(primitive(2), make([]byte, 20))))
			if !f.omitServerCaps {
				signed1.Children = append(signed1.Children, value(primitive(6), serverCaps))
			}
			reply["euiccCiPKIdToBeUsed"] = value(bertlv.Universal.Primitive(4), nil)
		}
		if f.serverVersion == V3 && !f.omitStapling || f.unexpectedCRL {
			reply["crlList"] = children(constructed(2))
		}
		// subjectAltName with registeredID 1.2.3, signed and checked by the card.
		extension := children(sequence, value(bertlv.Universal.Primitive(6), []byte{0x55, 0x1d, 0x11}), value(bertlv.Universal.Primitive(4), []byte{0x30, 4, 0x88, 2, 42, 3}))
		aki := append([]byte{0x30, 22, 0x80, 20}, make([]byte, 20)...)
		authority := children(sequence, value(bertlv.Universal.Primitive(6), []byte{0x55, 0x1d, 0x23}), value(bertlv.Universal.Primitive(4), aki))
		reply["serverCertificate"] = children(sequence, children(sequence, children(constructed(3), children(sequence, extension, authority))))
		if f.editInitiateReply != nil {
			f.editInitiateReply(reply)
		}
	case "authenticateClient":
		if f.version == V2 {
			var request sgp22.AuthenticateClientRequest
			dec := json.NewDecoder(req.Body)
			dec.DisallowUnknownFields()
			if err := dec.Decode(&request); err != nil {
				return nil, err
			}
			if !bytes.Equal(request.TransactionID, []byte{1}) || !hasTag(request.Response, constructed(56)) || request.DeleteNotificationForDC != nil {
				return nil, errors.New("invalid v2 authenticateClient request")
			}
		}
		if f.emptyAuthReply {
			break
		}
		if f.cascade && req.URL.Host != "dp.example" {
			next, id := "alt.example", "ALT"
			if req.URL.Host == "alt.example" {
				next, id = "dp.example", "DOWNLOAD"
			}
			eventType := f.eventType
			if eventType == 0 {
				eventType = 1
			}
			record := children(sequence, value(bertlv.Universal.Primitive(12), []byte(id)), value(bertlv.Universal.Primitive(12), []byte(next)), value(bertlv.Universal.Primitive(2), []byte{eventType}))
			if f.unsignedEvent {
				reply["eventEntries"] = []sgp22.EventEntry{{EventID: id, Address: next}}
				if f.editEventReply != nil {
					f.editEventReply(reply)
				}
				break
			}
			eventTx := byte(1)
			if f.eventTxMismatch {
				eventTx = 2
			}
			reply["smdsSigned2"] = children(sequence, value(primitive(0), []byte{eventTx}), children(constructed(0), children(constructed(1), record)))
			reply["smdsSignature2"] = signature()
			break
		}
		reply["smdpSigned2"] = children(sequence, value(primitive(0), []byte{1}), value(bertlv.Universal.Primitive(1), []byte{0}))
		if f.badSigned2DER {
			// Valid BER, but the length of the transaction ID uses long form.
			reply["smdpSigned2"] = []byte{0x30, 7, 0x80, 0x81, 1, 1, 1, 1, 0}
		} else if f.rpmAfterInstall {
			signed := reply["smdpSigned2"].(*bertlv.TLV)
			signed.Children = append(signed.Children, value(bertlv.Universal.Primitive(5), nil))
		}
		reply["smdpSignature2"] = signature()
		reply["smdpCertificate"] = children(sequence)
		reply["profileMetadata"] = f.metadata
	case "getBoundProfilePackage":
		f.requestedBPP = true
		if f.cancelBPP != nil {
			f.cancelBPP()
			return nil, req.Context().Err()
		}
		if f.bppIDMismatch {
			reply["transactionId"] = "02"
		}
		reply["boundProfilePackage"] = f.packageForCard()
	case "cancelSession":
		f.cancelReports++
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
	return &http.Response{Header: http.Header{"X-Admin-Protocol": {"gsma/rsp/v2.1.0"}, "Content-Type": {"application/json;charset=UTF-8"}}, StatusCode: status, Body: io.NopCloser(&body)}, nil
}

func (f *downloadFixture) client() *Client {
	return &Client{version: f.version, APDU: f, HTTP: &rsphttp.Client{Client: &http.Client{Transport: f}}}
}

func (f *downloadFixture) options() *DownloadOptions {
	return &DownloadOptions{Device: DeviceInfo{TAC: "35693803"}, Confirm: func(context.Context, *sgp22.ProfileInfo, bool) error { return nil }, GetConfirmationCode: func(context.Context) (string, error) { return "1234", nil }}
}

func (f *downloadFixture) download() (*ProfileResult, error) {
	opts := f.options()
	if f.confirmErr != nil {
		opts.Confirm = func(context.Context, *sgp22.ProfileInfo, bool) error { return f.confirmErr }
	}
	return f.client().DownloadProfile(context.Background(), &ActivationCode{SMDP: &url.URL{Scheme: "https", Host: "dp.example"}, ConfirmationCodeRequired: true}, opts)
}

type cancelingInstallCard struct {
	*downloadFixture
	cancel context.CancelFunc
}

func (card *cancelingInstallCard) TransmitRaw(ctx context.Context, segment []byte) ([]byte, error) {
	data, err := card.downloadFixture.TransmitRaw(ctx, segment)
	card.cancel()
	return data, err
}

func TestDownloadCanceledBetweenBPPSegments(t *testing.T) {
	fixture := newDownloadFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := fixture.client()
	client.APDU = &cancelingInstallCard{downloadFixture: fixture, cancel: cancel}
	result, err := client.DownloadProfile(ctx, nil, fixture.options())
	if result != nil || !errors.Is(err, ErrStateUncertain) || !errors.Is(err, context.Canceled) {
		t.Fatalf("partial installation returned %+v, %v", result, err)
	}
	if fixture.segments != 1 || len(fixture.cancellations) != 0 || fixture.notifications != 0 {
		t.Fatalf("segments=%d cancellations=%v notifications=%d", fixture.segments, fixture.cancellations, fixture.notifications)
	}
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
				if result == nil || result.Installation == nil || result.Installed == failed || errors.As(err, &cardErr) != failed || errors.Is(err, ErrNotificationPending) != (ack != 204) || (err == nil) != (ack == 204 && !failed) {
					t.Fatalf("result=%v err=%v", result, err)
				}
				var failure *OperationError
				if err != nil && (!errors.As(err, &failure) || errors.As(failure.Execution, &cardErr) != failed ||
					(failure.Notification != nil) != (ack != 204) || failure.FollowupRPM != nil || failure.RecoveryCleanup != nil) {
					t.Fatalf("unexpected failure stages: %+v", failure)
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

func TestDownloadRejectsMismatchedReceipt(t *testing.T) {
	for _, test := range []struct {
		name      string
		id        byte
		recipient string
	}{
		{"transaction", 2, "dp.example"},
		{"recipient", 1, "other.example"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newDownloadFixture(t)
			fixture.receiptID, fixture.receiptAddress = test.id, test.recipient
			result, err := fixture.download()
			var failure *OperationError
			if result == nil || result.Installation == nil || result.Installed ||
				!errors.As(err, &failure) || !errors.Is(failure.Execution, ErrStateUncertain) || failure.Notification != nil {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if fixture.notifications != 0 || len(fixture.removed) != 0 || len(fixture.cancellations) != 0 {
				t.Fatalf("notifications=%d removed=%v cancellations=%v", fixture.notifications, fixture.removed, fixture.cancellations)
			}
		})
	}
}

func TestDownloadCanceledDuringBPPRequest(t *testing.T) {
	fixture := newDownloadFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fixture.cancelBPP = cancel
	result, err := fixture.client().DownloadProfile(ctx, nil, fixture.options())
	if result != nil || !errors.Is(err, context.Canceled) || errors.Is(err, ErrStateUncertain) {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if !fixture.requestedBPP || fixture.segments != 0 || fixture.cancelReports != 1 ||
		!slices.Equal(fixture.cancellations, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonPostponed}) {
		t.Fatalf("BPP=%t segments=%d cancellations=%v reports=%d", fixture.requestedBPP, fixture.segments, fixture.cancellations, fixture.cancelReports)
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
		{"proxy configuration added after consent", func(f *downloadFixture) { f.addBoundProxy = true }, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonMetadataMismatch}},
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
	result, err := client.ProcessEvent(ctx, entries[0], opts)
	if err != nil || result == nil || result.Installation != nil || len(result.Events) != 1 || f.requestedBPP {
		t.Fatalf("cascade entries=%v result=%v err=%v", entries, result, err)
	}
	result, err = client.ProcessEvent(ctx, result.Events[0], opts)
	if err != nil || result == nil || !result.Installed || result.Events != nil || !slices.Equal(f.matchingIDs, []string{"", "ALT", "DOWNLOAD"}) {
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
		if err == nil || result != nil || f.requestedBPP || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22.CancelSessionReasonPostponed}) {
			t.Fatalf("missing confirmation: result=%v err=%v", result, err)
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
	_, err := f.client().ProcessEvent(ctx, sgp22.EventEntry{Address: "dp.example", EventID: "event"}, opts)
	if !errors.Is(err, context.Canceled) || f.challenges != 0 {
		t.Fatalf("err=%v challenges=%d", err, f.challenges)
	}
}

func TestProcessEventRejectsUnknownTypeBeforeIO(t *testing.T) {
	fixture := newDownloadFixture(t)
	event := sgp22.EventEntry{EventID: "event", Address: "dp.example", EventType: 99}
	result, err := fixture.client().ProcessEvent(t.Context(), event, fixture.options())
	if result != nil || err == nil || fixture.challenges != 0 || fixture.initRequests != 0 {
		t.Fatalf("result=%+v err=%v challenges=%d requests=%d", result, err, fixture.challenges, fixture.initRequests)
	}
}

func TestPrepareDownloadTransactionMismatch(t *testing.T) {
	f := newDownloadFixture(t)
	f.bppIDMismatch = true
	id := []byte{1}
	request := &prepareDownloadRequest{TransactionID: id}
	session := rspSession{client: f.client(), address: &url.URL{Scheme: "https", Host: "dp.example"}, id: id}
	pkg, err := session.fetchBoundProfilePackage(t.Context(), request)
	if pkg != nil || !errors.Is(err, errBPPTransactionMismatch) {
		t.Fatalf("pkg=%v err=%v", pkg, err)
	}
}

func TestDiscoveryRejectsInvalidProof(t *testing.T) {
	for _, tc := range []string{"card rejects signature", "signed transaction mismatch", "unsigned event list"} {
		t.Run(tc, func(t *testing.T) {
			f := newDownloadFixture(t)
			f.cascade = true
			switch tc {
			case "card rejects signature":
				f.signatureError = true
			case "signed transaction mismatch":
				f.eventTxMismatch = true
			case "unsigned event list":
				f.unsignedEvent = true
			}
			events, err := f.client().Discovery(t.Context(), &url.URL{Scheme: "https", Host: "root.example"}, f.options().Device, "")
			if err == nil || events != nil || f.requestedBPP {
				t.Fatalf("events=%v err=%v", events, err)
			}
			if !f.signatureError && !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22v3.CancelSessionReasonSessionAborted}) {
				t.Fatalf("cancel reasons: %v", f.cancellations)
			}
		})
	}
}

func TestDownloadFromCardDefault(t *testing.T) {
	f := newDownloadFixture(t)
	result, err := f.client().DownloadProfile(t.Context(), nil, f.options())
	if err != nil || result == nil || !slices.Equal(f.matchingSources, []uint64{0}) || !slices.Equal(f.matchingIDs, []string{""}) {
		t.Fatalf("result=%v err=%v source=%v matching=%v", result, err, f.matchingSources, f.matchingIDs)
	}
	f = newDownloadFixture(t)
	f.defaultAllowedCI = bytes.Repeat([]byte{1}, 20)
	if _, err := f.client().DownloadProfile(t.Context(), nil, f.options()); err == nil || f.challenges != 0 {
		t.Fatal("contacted default SM-DP+ without a matching card verification key")
	}
}

func TestDiscoveryRequiresNegotiatedSigning(t *testing.T) {
	f := newDownloadFixture(t)
	f.cascade, f.lacksEventSigning = true, true
	events, err := f.client().Discovery(t.Context(), &url.URL{Scheme: "https", Host: "root.example"}, f.options().Device, "")
	if err == nil || events != nil || len(f.cancellations) != 1 {
		t.Fatalf("events=%v err=%v cancellations=%v", events, err, f.cancellations)
	}
}

func TestSessionAbortedNotification(t *testing.T) {
	for _, tc := range []struct {
		name       string
		serverCaps []byte
		reports    int
	}{
		{"server supports reporting", []byte{3, 0xc8}, 1},
		{"server omits capability", []byte{6, 0xc0}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDownloadFixture(t)
			f.serverCapabilities, f.emptyAuthReply = tc.serverCaps, true
			_, err := f.download()
			if err == nil || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{sgp22v3.CancelSessionReasonSessionAborted}) || f.cancelReports != tc.reports || f.initRequests != 1 {
				t.Fatalf("err=%v cancels=%v reports=%d initiations=%d", err, f.cancellations, f.cancelReports, f.initRequests)
			}
		})
	}
}

func TestDownloadAdmission(t *testing.T) {
	for _, tc := range []struct {
		name       string
		serverCaps []byte
		addCardBit byte
		enterprise bool
		want       sgp22.CancelSessionReason
	}{
		{"empty name with support", []byte{4, 0xd0}, 0x08, false, sgp22v3.CancelSessionReasonEmptyProfileOrSPName},
		{"empty name without server support", []byte{6, 0xc0}, 0x08, false, sgp22.CancelSessionReasonUndefined},
		{"empty name without card support", []byte{4, 0xd0}, 0, false, sgp22.CancelSessionReasonUndefined},
		{"enterprise profile on unsupported card", nil, 0, true, sgp22v3.CancelSessionReasonEnterpriseProfilesNotSupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDownloadFixture(t)
			var info bertlv.TLV
			if err := info.UnmarshalBinary(f.info1); err != nil {
				t.Fatal(err)
			}
			info.First(primitive(8)).Value[3] |= tc.addCardBit
			var err error
			if f.info1, err = info.Bytes(); err != nil {
				t.Fatal(err)
			}
			f.serverCapabilities = tc.serverCaps
			if tc.enterprise {
				f.metadata.Children = append(f.metadata.Children, children(constructed(29), value(primitive(0), []byte("Enterprise"))))
			} else {
				f.metadata.First(sgp22.TagProfileName).Value = nil
			}
			if _, err := f.download(); err == nil || !slices.Equal(f.cancellations, []sgp22.CancelSessionReason{tc.want}) || f.cancelReports != 1 || f.requestedBPP {
				t.Fatalf("err=%v cancels=%v reports=%d BPP=%v", err, f.cancellations, f.cancelReports, f.requestedBPP)
			}
		})
	}
}
