package lpa

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	rsphttp "github.com/damonto/euicc-go/http"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// A lost delete response leaves the card and the LPAd journal on opposite
// sides of the same operation. A subsequent invocation sees the new card state.
type storedTransferFixture struct {
	sgp22.Transmitter
	handoff            *TransferHandoff
	code               string
	installed          bool
	lostDeleteResponse bool
	writesFail         bool
	deletes            int
}

func (f *storedTransferFixture) SaveHandoff(_ context.Context, _, _ string, h TransferHandoff) error {
	if f.writesFail {
		return errors.New("storage unavailable")
	}
	f.handoff = &h
	return nil
}

func (f *storedTransferFixture) LoadHandoff(_ context.Context, _, _ string) (TransferHandoff, error) {
	if f.handoff == nil {
		return TransferHandoff{}, fs.ErrNotExist
	}
	return *f.handoff, nil
}

func (f *storedTransferFixture) RemoveHandoff(_ context.Context, _, _ string) error {
	f.handoff = nil
	return nil
}

func (f *storedTransferFixture) Transmit(ctx context.Context, req bertlv.Marshaler, res bertlv.Unmarshaler) error {
	switch op := req.(type) {
	case *sgp22.GetEuiccDataRequest:
		return res.UnmarshalBERTLV(children(constructed(62), value(bertlv.Application.Primitive(26), make([]byte, 16))))
	case *sgp22v3.ProfileInfoListRequest:
		profiles := children(constructed(0))
		if f.installed {
			config := children(sgp22v3.TagDeviceChangeConfiguration, children(constructed(1), value(primitive(0), []byte(f.code)), value(primitive(1), nil)))
			profiles.Children = append(profiles.Children, children(new(sgp22v3.ProfileInfo).Tag(), value(sgp22.TagICCID, op.SearchCriteria.Value), value(sgp22.TagProfileState, []byte{0}), config))
		}
		return res.UnmarshalBERTLV(children(constructed(45), profiles))
	case *sgp22v3.RetrieveNotificationsListRequest:
		return res.UnmarshalBERTLV(children(constructed(43), children(constructed(0))))
	case *sgp22v3.ProfileOperationRequest:
		if op.Operation != sgp22.DeleteProfile || f.handoff == nil || !f.handoff.DeleteStoredProfile || !f.installed {
			return errors.New("unexpected card mutation")
		}
		f.installed = false
		f.deletes++
		if f.lostDeleteResponse {
			return errors.New("reader disconnected")
		}
		return res.UnmarshalBERTLV(children(constructed(uint64(op.Operation)), value(primitive(0), []byte{0})))
	}
	return fmt.Errorf("unexpected request %T", req)
}

func TestStoredTransferResumesAfterLostDeleteResponse(t *testing.T) {
	f := &storedTransferFixture{installed: true, code: "1$dp.example$TRANSFER", lostDeleteResponse: true}
	client := Client{version: V3, HTTP: new(rsphttp.Client), APDU: f}
	iccid := make(sgp22.ICCID, 10)
	opts := TransferOptions{Handoff: f, Confirm: func(context.Context, *sgp22.ProfileInfo, *sgp22.LocalisedTextMessage) error { return nil }}
	code, err := client.TransferProfile(t.Context(), iccid, opts)
	if !errors.Is(err, ErrStateUncertain) || code != nil || f.installed || f.handoff == nil || f.deletes != 1 {
		t.Fatalf("delete interrupted: code=%v err=%v journal=%v deletes=%d", code, err, f.handoff, f.deletes)
	}
	opts.Confirm = func(context.Context, *sgp22.ProfileInfo, *sgp22.LocalisedTextMessage) error { return ErrRejected }
	if code, err = client.TransferProfile(t.Context(), iccid, opts); code != nil || !errors.Is(err, ErrRejected) || f.handoff == nil {
		t.Fatalf("declined resumed transfer: code=%v err=%v", code, err)
	}
	opts.Confirm = func(context.Context, *sgp22.ProfileInfo, *sgp22.LocalisedTextMessage) error { return nil }
	code, err = client.TransferProfile(t.Context(), iccid, opts)
	if err != nil || code == nil || code.MatchingID != "TRANSFER" || f.deletes != 1 || f.handoff != nil {
		t.Fatalf("resumed transfer: code=%v err=%v deletes=%d", code, err, f.deletes)
	}
}

func TestStoredTransferPreservesSourceOnWriteFailureOrChangedConfiguration(t *testing.T) {
	f := &storedTransferFixture{installed: true, code: "1$dp.example$TRANSFER", writesFail: true}
	client := Client{version: V3, HTTP: new(rsphttp.Client), APDU: f}
	opts := TransferOptions{Handoff: f, Confirm: func(context.Context, *sgp22.ProfileInfo, *sgp22.LocalisedTextMessage) error { return nil }}
	try := func() {
		t.Helper()
		if code, err := client.TransferProfile(t.Context(), make(sgp22.ICCID, 10), opts); err == nil || code != nil || !f.installed || f.deletes != 0 {
			t.Fatalf("unexpected deletion or handoff: code=%v err=%v deletes=%d", code, err, f.deletes)
		}
	}
	try()
	f.handoff = &TransferHandoff{ActivationCode: "1$dp.example$PREVIOUS", DeleteStoredProfile: true}
	f.writesFail = false
	try()
}

func TestDeviceChangeDetectsLostVerifiedResponse(t *testing.T) {
	f := &storedTransferFixture{handoff: &TransferHandoff{AwaitingVerification: true}}
	client := Client{version: V3, HTTP: new(rsphttp.Client), APDU: f}
	opts := TransferOptions{Handoff: f, Confirm: func(context.Context, *sgp22.ProfileInfo, *sgp22.LocalisedTextMessage) error { return nil }}
	code, err := client.TransferProfile(t.Context(), make(sgp22.ICCID, 10), opts)
	if code != nil || !errors.Is(err, ErrStateUncertain) || f.handoff == nil || f.deletes != 0 {
		t.Fatalf("lost BF4B reply: code=%v err=%v", code, err)
	}
}

type verifyChangeCard struct {
	sgp22.Transmitter
	replies    []byte
	operations []string
}

func (c *verifyChangeCard) TransmitRaw(ctx context.Context, raw []byte) ([]byte, error) {
	c.operations = append(c.operations, "verify")
	if len(c.replies) == 0 {
		return nil, errors.New("lost response")
	}
	code := c.replies[0]
	c.replies = c.replies[1:]
	if code == 0 {
		return children(constructed(75), children(constructed(0))).Bytes()
	}
	return children(constructed(75), value(primitive(1), []byte{code})).Bytes()
}

func (c *verifyChangeCard) Transmit(ctx context.Context, req bertlv.Marshaler, resp bertlv.Unmarshaler) error {
	op := req.(*sgp22v3.ProfileOperationRequest)
	if op.Operation != sgp22.DisableProfile {
		return errors.New("unexpected profile operation")
	}
	c.operations = append(c.operations, "disable")
	return resp.UnmarshalBERTLV(children(constructed(50), value(primitive(0), []byte{0})))
}

func TestVerifyDeviceChangeRetry(t *testing.T) {
	for _, tc := range []struct {
		name          string
		replies       []byte
		ops           []string
		ok, uncertain bool
	}{
		{"card accepts first verification", []byte{0}, []string{"verify"}, true, false},
		{"card requests disable", []byte{8, 0}, []string{"verify", "disable", "verify"}, true, false},
		{"card rejects signature", []byte{2}, []string{"verify"}, false, false},
		{"second refusal", []byte{8, 8}, []string{"verify", "disable", "verify"}, false, false},
		{"lost card response", nil, []string{"verify"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := &verifyChangeCard{replies: tc.replies}
			client := Client{version: V3, APDU: card}
			confirm := &sgp22v3.ES9ConfirmDeviceChangeResponse{Signed5: children(sequence), Signature5: signature()}
			_, err := client.verifyDeviceChange(t.Context(), make(sgp22.ICCID, 10), confirm)
			if (err == nil) != tc.ok || errors.Is(err, ErrStateUncertain) != tc.uncertain || !slices.Equal(card.operations, tc.ops) {
				t.Fatalf("operations=%v err=%v", card.operations, err)
			}
		})
	}
}
