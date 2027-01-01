package lpa

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// ErrRecoveryCleanup means installation succeeded but its saved recovery record could not be removed.
var ErrRecoveryCleanup = errors.New("could not clear recovery record after installation")

// RecoverProfile requests recovery of a deleted Profile on the original
// eUICC (§3.11.2). The SM-DP+ determines whether the new device's signed
// installation result permits recovery.
func (c *Client) RecoverProfile(ctx context.Context, store RecoveryStore, iccid sgp22.ICCID, opts *DownloadOptions) (*ProfileResult, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	if store == nil || opts == nil || opts.Confirm == nil || len(iccid) != 10 {
		return nil, errors.New("recovery requires a store, ICCID, device and confirmation callback")
	}
	eid, err := c.EID(ctx)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%X", eid)
	record, err := store.Load(ctx, key, iccid.String())
	if err != nil {
		return nil, err
	}
	if record.EID != key || record.ICCID != iccid.String() || (len(record.AllowedCI) != 0 && len(record.AllowedCI) != 20) {
		return nil, errors.New("invalid recovery record for the selected profile")
	}
	if !time.Now().Before(record.ExpiresAt) {
		return nil, errors.Join(errors.New("profile recovery period expired"), store.Remove(ctx, key, iccid.String()))
	}
	resp, err := c.managementAuth(ctx, record.SMDPAddress, record.AllowedCI, opts.Device, sgp22v3.ContextProfileRecovery, iccid, nil, nil)
	if err != nil {
		return nil, err
	}
	recovery, ok := resp.operation.(profileRecoveryAuthorization)
	if !ok {
		return nil, errors.New("expected signed profile recovery response")
	}
	_, err = sgp22.InvokeAPDU(ctx, c.APDU, &sgp22v3.VerifyProfileRecoveryRequest{Signed4: recovery.signed, Signature4: recovery.signature})
	if err != nil {
		return nil, err
	}
	fields := recovery.signed.Find(bertlv.ContextSpecific.Primitive(1))
	if len(fields) != 1 || len(fields[0].Value) == 0 {
		return nil, errors.New("missing activation code in verified recovery response")
	}
	var code ActivationCode
	if err := code.UnmarshalText(fields[0].Value); err != nil {
		return nil, err
	}
	result, installErr := c.DownloadProfile(ctx, &code, opts)
	if result != nil && result.Installed {
		cleanup, cancel := cleanupContext(ctx)
		defer cancel()
		removeErr := store.Remove(cleanup, key, iccid.String())
		if removeErr != nil {
			failures := operationErrors(installErr)
			failures.RecoveryCleanup = removeErr
			return result, failures.err()
		}
	}
	return result, installErr
}
