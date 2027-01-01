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
	f := installFlow{}
	const qr = "LPA:1$download.example$ORDER-1$1.2.3$1$A14D8-971"
	f.form.paste(qr, &f.status)
	if !f.form.submit(&f, lpa.V2) || f.activation == nil || f.host != "download.example" {
		t.Fatalf("lost activation parameters: %+v", f)
	}
	if encoded, err := f.activation.MarshalText(); err != nil || string(encoded) != qr {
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
	f := installFlow{}
	f.form.paste("LPA:1$first.example$FIRST$1.2.3$1", &f.status)
	f.form.confirmation = "first-order-code"
	f.form.paste("LPA:invalid", &f.status)
	if f.form.submit(&f, lpa.V2) || f.form.confirmation != "" {
		t.Fatal("invalid replacement left the previous order ready to submit")
	}

	f.form.setCurrent("second.example")
	f.form.focus = matchingField
	f.form.setCurrent("SECOND")
	if !f.form.submit(&f, lpa.V2) || f.activation == nil || f.activation.SMDP.Host != "second.example" ||
		f.activation.MatchingID != "SECOND" || f.activation.OID != "" || f.activation.ConfirmationCodeRequired {
		t.Fatalf("new order inherited the previous server's metadata: %+v", f.activation)
	}
}

func TestReplacingPayloadClearsPreviousConfirmation(t *testing.T) {
	f := installFlow{}
	f.form.paste("LPA:1$first.example$FIRST", &f.status)
	f.form.confirmation = "first-order-code"
	f.form.paste("LPA:1$second.example$SECOND", &f.status)
	if !f.form.submit(&f, lpa.V2) || f.form.confirmation != "" {
		t.Fatal("new order retained the previous confirmation code")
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
