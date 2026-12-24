package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/damonto/euicc-go/lpa"
)

func TestRecoveryFilesSurviveReopen(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", root)
	store, err := OpenRecoveryFiles()
	if err != nil {
		t.Fatal(err)
	}
	r := lpa.RecoveryRecord{
		EID: "89049032123451234512345678901235", ICCID: "89000123456789012358",
		SMDPAddress: "smdp.example.com", AllowedCI: []byte("01234567890123456789"),
		ExpiresAt: time.Date(2030, 4, 6, 12, 30, 0, 0, time.UTC),
	}
	if err := store.Save(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "euicc", "recovery", r.EID+"-"+r.ICCID+".json")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private recovery file: %v %v", info, err)
	}
	store, err = OpenRecoveryFiles()
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(t.Context(), r.EID, r.ICCID)
	if err != nil || !reflect.DeepEqual(r, got) {
		t.Fatalf("load = %+v, %v", got, err)
	}
	if err := store.Remove(t.Context(), r.EID, r.ICCID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(t.Context(), r.EID, r.ICCID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("load after remove: %v", err)
	}
	if err := store.Remove(t.Context(), r.EID, "../anything"); err == nil {
		t.Fatal("unexpected success for invalid ICCID")
	}
}

func TestVerifiedHandoffReplacesPendingVerificationAfterReopen(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	store, err := OpenRecoveryFiles()
	if err != nil {
		t.Fatal(err)
	}
	eid, iccid := "89049032123451234512345678901235", "89000123456789012358"
	if err := store.SaveHandoff(t.Context(), eid, iccid, lpa.TransferHandoff{AwaitingVerification: true}); err != nil {
		t.Fatal(err)
	}
	verified := lpa.TransferHandoff{ActivationCode: "1$dp.example$TRANSFER", Recovery: &lpa.RecoveryRecord{EID: eid, ICCID: iccid, SMDPAddress: "dp.example", ExpiresAt: time.Date(2030, 4, 6, 12, 30, 0, 0, time.UTC)}}
	if err := store.SaveHandoff(t.Context(), eid, iccid, verified); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenRecoveryFiles()
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.LoadHandoff(t.Context(), eid, iccid)
	if err != nil || !reflect.DeepEqual(got, verified) {
		t.Fatalf("handoff after restart: %#v, %v", got, err)
	}
	if err := reopened.RemoveHandoff(t.Context(), eid, iccid); err != nil {
		t.Fatal(err)
	}
	_, err = reopened.LoadHandoff(t.Context(), eid, iccid)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("handoff after removal: %v", err)
	}
}
