package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

type deletionCard struct {
	sgp22.Transmitter
	id      sgp22.ICCID
	state   []byte
	deleted bool
}

func (c *deletionCard) Transmit(ctx context.Context, req bertlv.Marshaler, res bertlv.Unmarshaler) error {
	switch req := req.(type) {
	case *sgp22.ProfileInfoListRequest[sgp22.ProfileInfo, *sgp22.ProfileInfo]:
		fields := []*bertlv.TLV{bertlv.NewValue(sgp22.TagICCID, c.id)}
		if c.state != nil {
			fields = append(fields, bertlv.NewValue(sgp22.TagProfileState, c.state))
		}
		p := bertlv.NewChildren(new(sgp22.ProfileInfo).Tag(), fields...)
		return res.UnmarshalBERTLV(bertlv.NewChildren(req.Tag(), bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0), p)))
	case *sgp22.ProfileOperationRequest:
		if req.Operation != sgp22.DeleteProfile || !bytes.Equal(req.Identifier.Value, c.id) {
			return errors.New("unexpected write to card")
		}
		c.deleted = true
		return res.UnmarshalBERTLV(bertlv.NewChildren(bertlv.ContextSpecific.Constructed(uint64(req.Operation)), bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), []byte{0})))
	default:
		return fmt.Errorf("unexpected request %T", req)
	}
}

func TestProfilesUseDefaultLPAEdition(t *testing.T) {
	const id = "0123456789012345678"
	iccid, err := sgp22.NewICCID(id)
	if err != nil {
		t.Fatal(err)
	}
	card := &deletionCard{id: iccid, state: []byte{1}}
	session := &cardSession{client: &lpa.Client{APDU: card}}
	profiles, err := session.Profiles(t.Context())
	if err != nil || len(profiles) != 1 || profiles[0].ICCID != id || profiles[0].State != sgp22.ProfileEnabled || profiles[0].Port != nil {
		t.Fatalf("profiles=%+v err=%v", profiles, err)
	}
}

func TestDeleteRequiresCurrentDisabledState(t *testing.T) {
	const id = "0123456789012345678"
	iccid, err := sgp22.NewICCID(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name    string
		state   []byte
		deleted bool
	}{
		{"enabled", []byte{1}, false}, {"missing state", nil, false}, {"disabled", []byte{0}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			card := &deletionCard{id: iccid, state: tt.state}
			s := &cardSession{client: &lpa.Client{APDU: card}}
			err := s.Delete(t.Context(), id)
			if (err == nil) != tt.deleted || card.deleted != tt.deleted {
				t.Fatalf("deleted=%v, error=%v", card.deleted, err)
			}
		})
	}
}

func TestTerminalConsent(t *testing.T) {
	calls := 0
	opts, err := (&cardSession{}).terminalOptions(&lpa.DownloadOptions{Confirm: func(context.Context, *sgp22.ProfileInfo, bool) error { calls++; return lpa.ErrRejected }})
	if err != nil {
		t.Fatal(err)
	}
	if err := opts.Confirm(t.Context(), nil, true); !errors.Is(err, lpa.ErrRejected) || calls != 1 {
		t.Fatalf("strong consent: %v (%d callbacks)", err, calls)
	}
	if err := opts.Confirm(t.Context(), nil, false); !errors.Is(err, lpa.ErrRejected) || calls != 2 {
		t.Fatalf("ordinary consent: %v (%d callbacks)", err, calls)
	}
}
