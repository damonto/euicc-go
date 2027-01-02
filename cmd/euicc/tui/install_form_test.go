package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

func TestDownloadPastePreservesOperatorRequirements(t *testing.T) {
	var form downloadForm
	const qr = "LPA:1$download.example$ORDER-1$1.2.3$1$A14D8-971"
	if err := form.paste(qr); err != nil {
		t.Fatal(err)
	}
	ac, err := form.submit(lpa.V2, false)
	if err != nil || ac == nil || ac.SMDP.Host != "download.example" {
		t.Fatalf("lost activation parameters: %v", err)
	}
	if encoded, err := ac.MarshalText(); err != nil || string(encoded) != qr {
		t.Fatalf("activation payload %q, error %v", encoded, err)
	}
}

func TestTransferCodeRequiresV3BeforeIdentityPrompt(t *testing.T) {
	code := "LPA:1$dp.example$ORDER$$$$BF6346BF2F005F3740" + strings.Repeat("00", 64)
	m := newModel(t.Context(), nil)
	defer m.cancel()
	m.startInstall(downloadOperation, activationPage)
	m.installUpdate(tea.PasteMsg{Content: code})
	f := m.install
	if cmd := m.installSubmit(); cmd != nil || f.page != activationPage || !strings.Contains(f.status, "--rsp-version v3") {
		t.Fatalf("v2 transfer code reached page %d with status %q", f.page, f.status)
	}
	m.version = lpa.V3
	m.installSubmit()
	if f.page != identityPage || f.activation == nil {
		t.Fatal("v3 transfer code did not reach the identity page intact")
	}
	if encoded, err := f.activation.MarshalText(); err != nil || string(encoded) != code {
		t.Fatalf("transfer payload %q, error %v", encoded, err)
	}
}

func TestReplaceDownloadOrder(t *testing.T) {
	var form downloadForm
	if err := form.paste("LPA:1$first.example$FIRST$1.2.3$1"); err != nil {
		t.Fatal(err)
	}
	form.confirmation = "first-order-code"
	if err := form.paste("LPA:invalid"); err == nil {
		t.Fatal("accepted an invalid replacement")
	}
	if _, err := form.submit(lpa.V2, false); err == nil || form.confirmation != "" || form.payload != nil {
		t.Fatal("invalid replacement left the previous order ready to submit")
	}

	form.setCurrent("second.example")
	form.focus = matchingField
	form.setCurrent("SECOND")
	ac, err := form.submit(lpa.V2, false)
	if err != nil || ac == nil || ac.SMDP.Host != "second.example" ||
		ac.MatchingID != "SECOND" || ac.OID != "" || ac.ConfirmationCodeRequired {
		t.Fatalf("new order inherited the previous server's metadata: %+v, err %v", ac, err)
	}
}

func TestConfirmationBelongsToOneOrder(t *testing.T) {
	for _, tc := range []struct {
		name, code, want string
	}{
		{"same order", "LPA:1$FIRST.example$FIRST", "12345"},
		{"different server", "LPA:1$second.example$FIRST", ""},
		{"different matching ID", "1$first.example$SECOND", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := downloadForm{host: "first.example", matching: "FIRST", confirmation: "12345"}
			if err := form.paste(tc.code); err != nil {
				t.Fatal(err)
			}
			if _, err := form.submit(lpa.V2, false); err != nil || form.confirmation != tc.want {
				t.Fatalf("unexpected confirmation for replacement order, err %v", err)
			}
		})
	}
}

func TestEditingServerDiscardsPreviousOrder(t *testing.T) {
	m, _ := setup(t)
	press(m, 'a')
	m.Update(tea.PasteMsg{Content: "LPA:1$old.example$FIRST$1.2.3$1"})
	press(m, tea.KeyUp)
	typeText(m, "12345")
	press(m, tea.KeyTab)
	clearText(m)
	typeText(m, "new.example")
	press(m, tea.KeyEnter)
	f := m.install
	if f.page != identityPage || f.host != "new.example" || f.activation == nil ||
		f.activation.MatchingID != "" || f.activation.OID != "" || f.form.confirmation != "" {
		t.Fatal("editing the address carried credentials to a new server")
	}
}

func TestManualOrderCanStartWithMatchingID(t *testing.T) {
	m, _ := setup(t)
	press(m, 'a')
	press(m, tea.KeyTab)
	typeText(m, "FIRST")
	press(m, tea.KeyUp)
	for _, ch := range "original.example" {
		typeText(m, string(ch))
	}
	press(m, tea.KeyEnter)
	f := m.install
	if f.activation == nil || f.activation.MatchingID != "FIRST" {
		t.Fatal("typing the initial hostname lost the matching ID")
	}
	press(m, tea.KeyF3)
	press(m, tea.KeyBackspace)
	if f.form.matching != "" || f.form.payload != nil {
		t.Fatal("changing a submitted hostname kept the matching ID")
	}
}

func TestTypedActivationReplacesOrderBeforeConfirmation(t *testing.T) {
	m, _ := setup(t)
	press(m, 'a')
	f := m.install
	typeText(m, "old.example")
	press(m, tea.KeyUp)
	typeText(m, "12345")
	press(m, tea.KeyUp)
	typeText(m, "LPA:1$new.example$ORDER")
	press(m, tea.KeyEnter)
	if f.page != identityPage || f.host != "new.example" || f.activation == nil || f.activation.MatchingID != "ORDER" || f.form.confirmation != "" {
		t.Fatal("typed activation retained the previous order or its confirmation")
	}
	press(m, tea.KeyF3)
	clearText(m)
	typeText(m, "1$third.example$OTHER")
	press(m, tea.KeyTab)
	typeText(m, "54321")
	press(m, tea.KeyEnter)
	if f.page != identityPage || f.host != "third.example" || f.form.confirmation != "54321" {
		t.Fatal("lost confirmation entered after the new activation code")
	}
}

func TestRPMDefaultActivation(t *testing.T) {
	m, _ := setup(t)
	m.startInstall(rpmOperation, activationPage)
	press(m, tea.KeyUp)
	if m.install.form.focus != matchingField || strings.Contains(m.View().Content, "Confirmation code") {
		t.Fatal("RPM should not ask for a confirmation code")
	}
	press(m, tea.KeyEnter)
	if m.install.page != identityPage || m.install.activation != nil || m.install.host != "" {
		t.Fatal("blank RPM form should use the default SM-DP+")
	}
}

type missingOrderCard struct {
	installTestCard
	activations []*lpa.ActivationCode
}

func (c *missingOrderCard) Download(ctx context.Context, activation *lpa.ActivationCode, o *lpa.DownloadOptions) (*lpa.ProfileResult, error) {
	c.activations = append(c.activations, activation)
	if len(c.activations) == 1 {
		return nil, &sgp22.ServerError{Status: sgp22.StatusFailed, Details: &sgp22.StatusCodeData{SubjectCode: "8.2.6", ReasonCode: "3.8"}}
	}
	return c.installTestCard.Download(ctx, activation, o)
}

func TestMissingMatchingIDAndPrefilledConfirmation(t *testing.T) {
	c := new(missingOrderCard)
	h := newInstallHarness(t, c, downloadOperation)
	h.m.installUpdate(tea.PasteMsg{Content: "download.example"})
	for range 2 {
		h.m.installUpdate(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	h.m.installUpdate(tea.PasteMsg{Content: "01234"})
	if content := h.m.View().Content; strings.Contains(content, "01234") || !strings.Contains(content, "download.example") {
		t.Fatalf("unexpected form: %s", content)
	}
	h.key("enter")
	h.m.installUpdate(tea.PasteMsg{Content: "01234567"})
	h.key("enter")
	h.until(matchingPage)
	h.m.installUpdate(tea.PasteMsg{Content: "ORDER-1"})
	h.key("enter")
	h.until(consentPage)
	h.key("y")
	h.until(outcomePage)
	if f := h.m.install; f.form != (downloadForm{}) || f.activation != nil || f.input != "" || f.device.TAC != "" {
		t.Fatal("the result retained credentials after retry")
	}
	if !h.m.install.outcome.Installed || len(c.activations) != 2 || c.activations[0].SMDP.Host != "download.example" ||
		c.activations[1].SMDP.Host != "download.example" || c.activations[0].MatchingID != "" || c.activations[1].MatchingID != "ORDER-1" {
		t.Fatal("unexpected retry or missing outcome")
	}
}

func TestDownloadProgressTracksStages(t *testing.T) {
	m := newModel(t.Context(), nil)
	m.install = &installFlow{page: progressPage, stage: lpa.DownloadStagePrepareDownload}
	content := strings.Join(m.installPane(60, 8), "\n")
	for _, want := range []string{"Preparing download", "Stage 2 of 3", "█", "▓", "░"} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %q: %s", want, content)
		}
	}
}
