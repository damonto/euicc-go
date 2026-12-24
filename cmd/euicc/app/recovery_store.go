package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
)

// RecoveryFiles stores each deleted Profile's recovery information atomically.
type RecoveryFiles struct {
	dir string
}

var _ lpa.RecoveryStore = RecoveryFiles{}

func OpenRecoveryFiles() (RecoveryFiles, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return RecoveryFiles{}, err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return RecoveryFiles{dir: filepath.Join(base, "euicc", "recovery")}, nil
}

func (s RecoveryFiles) path(eid, iccid string) (string, error) {
	if len(eid) != 32 || (len(iccid) != 19 && len(iccid) != 20) || strings.Trim(eid+iccid, "0123456789") != "" {
		return "", errors.New("invalid recovery EID or ICCID")
	}
	return filepath.Join(s.dir, eid+"-"+iccid+".json"), nil
}

func (s RecoveryFiles) Save(ctx context.Context, r lpa.RecoveryRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := s.path(r.EID, r.ICCID)
	if err != nil {
		return err
	}
	if r.SMDPAddress == "" || r.ExpiresAt.IsZero() {
		return errors.New("missing recovery address or expiration")
	}
	return s.writeRecord(ctx, path, r)
}

func (s RecoveryFiles) writeRecord(ctx context.Context, path string, record any) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".record-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(record)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close(), ctx.Err()); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return s.sync()
}

func (s RecoveryFiles) Load(ctx context.Context, eid, iccid string) (lpa.RecoveryRecord, error) {
	var r lpa.RecoveryRecord
	if err := ctx.Err(); err != nil {
		return r, err
	}
	path, err := s.path(eid, iccid)
	if err != nil {
		return r, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(b, &r); err != nil {
		return lpa.RecoveryRecord{}, err
	}
	if r.EID != eid || r.ICCID != iccid || r.SMDPAddress == "" || r.ExpiresAt.IsZero() {
		return lpa.RecoveryRecord{}, errors.New("invalid recovery record")
	}
	return r, nil
}

func (s RecoveryFiles) Remove(ctx context.Context, eid, iccid string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := s.path(eid, iccid)
	if err != nil {
		return err
	}
	if err = os.Remove(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.sync()
}

func (s RecoveryFiles) sync() error {
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (s *cardSession) Recover(ctx context.Context, iccid string, opts *lpa.DownloadOptions, rpm lpa.RPMOptions) (InstallResult, error) {
	store, err := OpenRecoveryFiles()
	if err != nil {
		return InstallResult{}, err
	}
	id, err := sgp22.NewICCID(iccid)
	if err != nil {
		return InstallResult{}, err
	}
	options, err := s.terminalOptions(opts)
	if err != nil {
		return InstallResult{}, err
	}
	rpm.TargetPort = s.target.Port
	result, err := s.client.RecoverProfileWithRPM(ctx, store, id, options, rpm)
	return managementOutcome(result, err), err
}

func (s RecoveryFiles) handoffs() RecoveryFiles {
	return RecoveryFiles{dir: filepath.Join(s.dir, "handoffs")}
}

func (s RecoveryFiles) SaveHandoff(ctx context.Context, eid, iccid string, record lpa.TransferHandoff) error {
	h := s.handoffs()
	path, err := h.path(eid, iccid)
	if err != nil {
		return err
	}
	return h.writeRecord(ctx, path, record)
}
func (s RecoveryFiles) LoadHandoff(ctx context.Context, eid, iccid string) (lpa.TransferHandoff, error) {
	if err := ctx.Err(); err != nil {
		return lpa.TransferHandoff{}, err
	}
	path, err := s.handoffs().path(eid, iccid)
	if err != nil {
		return lpa.TransferHandoff{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return lpa.TransferHandoff{}, err
	}
	var value lpa.TransferHandoff
	err = json.Unmarshal(raw, &value)
	return value, err
}
func (s RecoveryFiles) RemoveHandoff(ctx context.Context, eid, iccid string) error {
	return s.handoffs().Remove(ctx, eid, iccid)
}
