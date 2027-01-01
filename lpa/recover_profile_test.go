package lpa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type recoveryFixture struct {
	*downloadFixture
	RecoveryStore
	record            RecoveryRecord
	cardError         byte
	removeErr         error
	verified, cleared bool
}

func (f *recoveryFixture) Load(_ context.Context, eid, iccid string) (RecoveryRecord, error) {
	if f.record.EID != eid || f.record.ICCID != iccid {
		return RecoveryRecord{}, errors.New("wrong identity")
	}
	return f.record, nil
}

func (f *recoveryFixture) Remove(_ context.Context, eid, iccid string) error {
	if f.record.EID != eid || f.record.ICCID != iccid {
		return errors.New("wrong identity")
	}
	f.cleared = f.removeErr == nil
	return f.removeErr
}

func (f *recoveryFixture) Transmit(ctx context.Context, req bertlv.Marshaler, res bertlv.Unmarshaler) error {
	switch op := req.(type) {
	case *sgp22.GetEuiccDataRequest:
		return res.UnmarshalBERTLV(children(constructed(62), value(bertlv.Application.Primitive(26), make([]byte, 16))))
	case *sgp22v3.AuthenticateServerRequest:
		if f.challenges == 1 && (op.ContextKind != sgp22v3.ContextProfileRecovery || op.ICCID.String() != f.record.ICCID) {
			return errors.New("recovery context missing")
		}
	case *sgp22v3.VerifyProfileRecoveryRequest:
		if f.cardError != 0 {
			return res.UnmarshalBERTLV(children(constructed(98), value(primitive(1), []byte{f.cardError})))
		}
		f.verified = true
		return res.UnmarshalBERTLV(children(constructed(98), value(primitive(0), nil)))
	}
	return f.downloadFixture.Transmit(ctx, req, res)
}

func (f *recoveryFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "recover.example" && path.Base(req.URL.Path) == "authenticateClient" {
		defer req.Body.Close()
		reply := map[string]any{
			"header":        map[string]any{"functionExecutionStatus": map[string]string{"status": "Executed-Success"}},
			"transactionId": "01", "smdpSignature4": signature(),
			"smdpSigned4": children(sequence, value(primitive(0), []byte{1}), value(bertlv.Universal.Primitive(1), []byte{0}), value(primitive(1), []byte("1$dp.example$RECOVER"))),
		}
		encoded, err := json.Marshal(reply)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Admin-Protocol": {"gsma/rsp/v2.1.0"}, "Content-Type": {"application/json;charset=UTF-8"}}, Body: io.NopCloser(bytes.NewReader(encoded))}, nil
	}
	if req.URL.Host == "dp.example" && !f.verified {
		return nil, errors.New("download before recovery verification")
	}
	return f.downloadFixture.RoundTrip(req)
}

func TestRecoverProfile(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cardError     byte
		expired       bool
		failedInstall bool
		shouldClear   bool
	}{
		{"verified and installed", 0, false, false, true},
		{"expired", 0, true, false, true},
		{"card rejected signature", 2, false, false, false},
		{"new download failed", 0, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &recoveryFixture{downloadFixture: newDownloadFixture(t), cardError: tc.cardError}
			f.record = RecoveryRecord{EID: strings.Repeat("0", 32), ICCID: strings.Repeat("0", 20), SMDPAddress: "recover.example", ExpiresAt: time.Now().Add(time.Hour)}
			if tc.expired {
				f.record.ExpiresAt = time.Now().Add(-time.Minute)
			}
			f.installationFails = tc.failedInstall
			client := f.client()
			client.APDU, client.HTTP.Client.Transport = f, f
			result, err := client.RecoverProfile(t.Context(), f, sgp22.ICCID(make([]byte, 10)), f.options())
			wantErr := tc.cardError != 0 || tc.expired || tc.failedInstall
			if (err != nil) != wantErr || f.cleared != tc.shouldClear || f.verified != (tc.cardError == 0 && !tc.expired) || (!wantErr && result == nil) {
				t.Fatalf("receipt %v error %v cleared %t verified %t", result, err, f.cleared, f.verified)
			}
			if (tc.expired && f.challenges != 0) || tc.cardError != 0 && f.requestedBPP {
				t.Fatalf("unexpected protocol side effect: challenges %d, BPP %t", f.challenges, f.requestedBPP)
			}
		})
	}
}

func TestRecoverProfileCleanupFailure(t *testing.T) {
	f := &recoveryFixture{downloadFixture: newDownloadFixture(t), removeErr: errors.New("disk error")}
	f.record = RecoveryRecord{EID: strings.Repeat("0", 32), ICCID: strings.Repeat("0", 20), SMDPAddress: "recover.example", ExpiresAt: time.Now().Add(time.Hour)}
	client := f.client()
	client.APDU, client.HTTP.Client.Transport = f, f
	result, err := client.RecoverProfile(t.Context(), f, sgp22.ICCID(make([]byte, 10)), f.options())
	if result == nil || !result.Installed || result.Installation.Valid() != nil || !errors.Is(err, ErrRecoveryCleanup) || !errors.Is(err, f.removeErr) || f.cleared {
		t.Fatalf("receipt %v error %v cleared %t", result, err, f.cleared)
	}
}
