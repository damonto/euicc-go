package cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

type backendStub struct {
	previews     map[app.Target][]app.ActiveProfile
	devices      []app.Device
	discoveryErr error
	scans        int
	previewCalls int
	target       app.Target
	card         *cardStub
}

func (b *backendStub) Discover(context.Context) ([]app.Device, error) {
	b.scans++
	return b.devices, b.discoveryErr
}

func (b *backendStub) PreviewProfiles(_ context.Context, t app.Target) ([]app.ActiveProfile, error) {
	b.previewCalls++
	return b.previews[t], nil
}

func (b *backendStub) Open(ctx context.Context, target app.Target) (app.Session, error) {
	b.target = target
	return b.card, nil
}

type cardStub struct {
	app.Session
	profiles     []app.Profile
	port         *byte
	id, nickname string
	closes       int
}

func (c *cardStub) Profiles(context.Context) ([]app.Profile, error) { return c.profiles, nil }
func (c *cardStub) Switch(context.Context, string, bool) (*byte, error) {
	return c.port, nil
}
func (*cardStub) Notifications(context.Context) ([]app.Notification, error) { return nil, nil }
func (*cardStub) DiscoverEvents(context.Context, string, lpa.DeviceInfo) ([]sgp22.EventEntry, error) {
	return nil, nil
}
func (c *cardStub) Rename(ctx context.Context, id, nickname string) error {
	c.id, c.nickname = id, nickname
	return nil
}
func (c *cardStub) Close() error {
	c.closes++
	return nil
}

func TestPartialDiscoveryKeepsResults(t *testing.T) {
	b := &backendStub{devices: []app.Device{{Driver: "qmi", Device: "/dev/test"}}, discoveryErr: errors.New("reader service unavailable")}
	var out, diag bytes.Buffer
	if code := Run(t.Context(), []string{"device", "list"}, strings.NewReader(""), &out, &diag, b); code != 1 {
		t.Fatalf("exit code %d", code)
	}
	var devices []app.Device
	if err := json.Unmarshal(out.Bytes(), &devices); err != nil || len(devices) != 1 || devices[0] != b.devices[0] {
		t.Fatalf("result %q", out.String())
	}
	if !strings.Contains(diag.String(), b.discoveryErr.Error()) {
		t.Fatalf("diagnostic %q", diag.String())
	}
}

func TestProfileQueries(t *testing.T) {
	b := &backendStub{devices: []app.Device{{Driver: "ccid", Device: "reader"}}, card: &cardStub{}}
	var out, diag bytes.Buffer
	query := []string{"profile", "list"}
	if code := Run(t.Context(), query, strings.NewReader(""), &out, &diag, b); code != 0 || out.String() != "[]\n" || diag.Len() != 0 {
		t.Fatalf("exit %d: %q, %q", code, out.String(), diag.String())
	}
	if b.target.Version != lpa.V2 {
		t.Fatalf("default RSP version = %v", b.target.Version)
	}
	out.Reset()
	b.card.profiles = []app.Profile{
		{ICCID: "0123456789012345678", State: sgp22.ProfileEnabled},
		{State: sgp22.ProfileDisabled},
		{State: sgp22.ProfileStateUnknown},
	}
	query = append([]string{"--rsp-version", "v3"}, query...)
	if code := Run(t.Context(), query, strings.NewReader(""), &out, &diag, b); code != 0 {
		t.Fatalf("exit %d: %q, %q", code, out.String(), diag.String())
	}
	var profiles []struct{ ICCID, State string }
	if err := json.Unmarshal(out.Bytes(), &profiles); err != nil || len(profiles) != 3 || profiles[0].ICCID != b.card.profiles[0].ICCID {
		t.Fatalf("profiles JSON %q, error %v", out.String(), err)
	}
	for index, want := range []string{"enabled", "disabled", "unknown"} {
		if profiles[index].State != want {
			t.Errorf("profile %d state = %q, want %q", index, profiles[index].State, want)
		}
	}
	if b.target.Version != lpa.V3 {
		t.Fatalf("explicit RSP version = %v", b.target.Version)
	}
	if b.card.closes != 2 {
		t.Fatalf("closed %d sessions", b.card.closes)
	}
}

func TestV3CommandsRequireOptInBeforeDeviceAccess(t *testing.T) {
	const id = "8944476500001224158"
	notification := "BF6346BF2F005F3740" + strings.Repeat("00", 64)
	for _, command := range [][]string{
		{"discovery", "process", "dp.example", "event", "1.2.3", "1"},
		{"rpm", "run", "--default"},
		{"profile", "update", id},
		{"profile", "transfer", id},
		{"profile", "recover", id},
		{"profile", "download", "--activation-code", "1$dp.example$ORDER$$$$" + notification},
	} {
		t.Run(strings.Join(command[:2], " "), func(t *testing.T) {
			args := append([]string{"--identity", "12345678"}, command...)
			var b backendStub
			var out, diag bytes.Buffer
			code := Run(t.Context(), args, strings.NewReader(""), &out, &diag, &b)
			if code != 2 || b.scans != 0 || b.target != (app.Target{}) || !strings.Contains(diag.String(), "--rsp-version v3") {
				t.Fatalf("exit %d, scans %d, target %+v, diagnostic %q", code, b.scans, b.target, diag.String())
			}
			if _, err := Parse(append([]string{"--rsp-version", "v3"}, args...)); err != nil {
				t.Fatalf("v3: %v", err)
			}
		})
	}
}

func TestEmptyListOutput(t *testing.T) {
	for _, args := range [][]string{
		{"device", "list"},
		{"--driver", "ccid", "--device", "reader", "notification", "list"},
		{"--driver", "ccid", "--device", "reader", "--identity", "12345678", "discovery", "list"},
	} {
		var out, diag bytes.Buffer
		code := Run(t.Context(), args, strings.NewReader(""), &out, &diag, &backendStub{card: &cardStub{}})
		if code != 0 || out.String() != "[]\n" || diag.Len() != 0 {
			t.Fatalf("%v: exit %d, output %q, diagnostic %q", args, code, out.String(), diag.String())
		}
	}
}

func TestSwitchResult(t *testing.T) {
	var port byte
	for _, tc := range []struct {
		port *byte
		want string
	}{{nil, "{}"}, {&port, `{"esim_port":0}`}} {
		b := &backendStub{card: &cardStub{port: tc.port}}
		var out, diag bytes.Buffer
		code := Run(t.Context(), []string{"--driver", "ccid", "--device", "reader", "--yes", "profile", "enable", "0123456789012345678"}, strings.NewReader(""), &out, &diag, b)
		if code != 0 || out.String() != tc.want+"\n" || diag.Len() != 0 {
			t.Fatalf("exit %d, output %q, diagnostic %q", code, out.String(), diag.String())
		}
	}
}

func TestDirectRename(t *testing.T) {
	b := &backendStub{card: &cardStub{}}
	var out, diag bytes.Buffer
	const id = "0123456789012345678"
	code := Run(t.Context(), []string{"--driver", "qmi", "--device", "/dev/test", "profile", "rename", id, "my profile"}, strings.NewReader(""), &out, &diag, b)
	if code != 0 || b.scans != 0 || b.target.Slot != 1 || b.card.closes != 1 || b.card.id != id || b.card.nickname != "my profile" || out.String() != "{}\n" {
		t.Fatalf("exit %d, backend %+v, card %+v, output %q: %s", code, b, b.card, out.String(), diag.String())
	}
}

func TestAmbiguousTarget(t *testing.T) {
	b := &backendStub{devices: []app.Device{{Driver: "ccid", Device: "reader one"}, {Driver: "ccid", Device: "reader two"}}}
	var out, diag bytes.Buffer
	if code := Run(t.Context(), []string{"profile", "list"}, strings.NewReader(""), &out, &diag, b); code != 2 || out.Len() != 0 || !strings.Contains(diag.String(), "reader one") || !strings.Contains(diag.String(), "reader two") {
		t.Fatalf("exit %d: %q, %q", code, out.String(), diag.String())
	}
	if b.previewCalls != 0 {
		t.Fatalf("queried profiles on %d devices before selecting a target", b.previewCalls)
	}
}

type cancelOnOpenBackend struct {
	backendStub
	cancel context.CancelFunc
}

func (b *cancelOnOpenBackend) Open(ctx context.Context, target app.Target) (app.Session, error) {
	b.cancel()
	return b.backendStub.Open(ctx, target)
}

func TestCanceledOpenClosesCardWithoutMutation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &cancelOnOpenBackend{backendStub: backendStub{card: &cardStub{}}, cancel: cancel}
	args := []string{"--driver", "ccid", "--device", "reader", "profile", "rename", "0123456789012345678", "Travel"}
	var out, diag bytes.Buffer
	code := Run(ctx, args, strings.NewReader(""), &out, &diag, b)
	if code != 1 || b.card.closes != 1 || b.card.id != "" || !strings.Contains(diag.String(), context.Canceled.Error()) {
		t.Fatalf("exit %d, card %+v, diagnostic %q", code, b.card, diag.String())
	}
}

type profileDetailCard struct {
	cardStub
	profile app.Profile
}

func (c *profileDetailCard) Profile(context.Context, string) (app.Profile, error) {
	return c.profile, nil
}

func TestProfileDetailOutput(t *testing.T) {
	const id = "8944476500001224158"
	const name = "Travel\nData"
	card := &profileDetailCard{profile: app.Profile{ICCID: id, Name: name}}
	var out, diag bytes.Buffer
	cmd := Command{name: "profile show", iccid: id}
	if err := cmd.execute(t.Context(), card, strings.NewReader(""), &out, &diag); err != nil {
		t.Fatal(err)
	}
	var profile app.Profile
	if err := json.Unmarshal(out.Bytes(), &profile); err != nil || profile.ICCID != id || profile.Name != name {
		t.Errorf("JSON detail: %s", out.String())
	}
}

type partialCardInfo struct{ cardStub }

func (c *partialCardInfo) CardInfo(context.Context) (app.CardInfo, error) {
	return app.CardInfo{EID: "1234", ReadErrors: []string{"EUICCInfo2: unavailable"}}, errors.New("EUICCInfo2: unavailable")
}

func TestCardInfoWritesPartialJSONOnError(t *testing.T) {
	var out, diag bytes.Buffer
	err := (Command{name: "card info"}).execute(t.Context(), &partialCardInfo{}, strings.NewReader(""), &out, &diag)
	if err == nil || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"eid":"1234"`) || !strings.Contains(out.String(), `"read_errors"`) {
		t.Fatalf("partial JSON: %s, %v", out.String(), err)
	}
}

func TestDeviceListShowsNameAndActiveProfile(t *testing.T) {
	modem := app.Device{Driver: "qmi", Device: "/dev/cdc-wdm0", Name: "USB modem"}
	active := app.ActiveProfile{Slot: 2, Nickname: "My line", Name: "Travel", Provider: "Example", ICCID: "89012345678901234567"}
	b := &backendStub{devices: []app.Device{modem}, previews: map[app.Target][]app.ActiveProfile{
		{Device: modem, Version: lpa.V3}: {active},
	}}
	args := []string{"--rsp-version", "v3", "device", "list"}
	var out, diag bytes.Buffer
	if code := Run(t.Context(), args, strings.NewReader(""), &out, &diag, b); code != 0 {
		t.Fatal(diag.String())
	}
	var entries []deviceEntry
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil || len(entries) != 1 || entries[0].Device != modem || len(entries[0].ActiveProfiles) != 1 || entries[0].ActiveProfiles[0] != active {
		t.Fatalf("unexpected device list: %s", out.String())
	}
}

func TestTestCITrustAnchor(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	expected := x509.NewCertPool()
	expected.AddCert(cert)
	for _, data := range [][]byte{der, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})} {
		path := filepath.Join(t.TempDir(), "ci")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		roots, err := loadTestCI(path)
		if err != nil || !roots.Equal(expected) {
			t.Fatalf("loadTestCI: %v", err)
		}
	}
	b := &backendStub{}
	var diag bytes.Buffer
	code := Run(t.Context(), []string{"--driver", "ccid", "--device", "fixture", "--test-ci", filepath.Join(t.TempDir(), "absent"), "notification", "send"}, strings.NewReader(""), &bytes.Buffer{}, &diag, b)
	if code != 2 || b.target.Device.Device != "" || !strings.Contains(diag.String(), "--test-ci") {
		t.Fatalf("exit %d, target %v, diagnostic %s", code, b.target, diag.String())
	}
}
