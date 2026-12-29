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
func (c Client) RecoverProfile(ctx context.Context, store RecoveryStore, iccid sgp22.ICCID, opts *DownloadOptions) (*sgp22.LoadBoundProfilePackageResponse, error) {
	result, err := c.recoverProfile(ctx, store, iccid, opts, nil)
	if result == nil {
		return nil, err
	}
	return result.Installation, err
}

// RecoverProfileWithRPM also handles signed pending RPM after reinstallation.
func (c Client) RecoverProfileWithRPM(ctx context.Context, store RecoveryStore, iccid sgp22.ICCID, opts *DownloadOptions, rpm RPMOptions) (*ManagementEventResult, error) {
	return c.recoverProfile(ctx, store, iccid, opts, &rpm)
}

func (c Client) recoverProfile(ctx context.Context, store RecoveryStore, iccid sgp22.ICCID, opts *DownloadOptions, rpm *RPMOptions) (*ManagementEventResult, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	if store == nil || opts == nil || opts.Confirm == nil || len(iccid) != 10 {
		return nil, errors.New("recovery requires a store, ICCID, device and confirmation callback")
	}
	eid, err := c.EID()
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
	c.HTTP = c.HTTP.WithContext(ctx)
	resp, err := c.managementAuth(record.SMDPAddress, record.AllowedCI, opts.Device, profileRecoveryAuthentication, iccid, nil, nil)
	if err != nil {
		return nil, err
	}
	recovery, ok := resp.operation.(profileRecoveryAuthorization)
	if !ok {
		return nil, errors.New("expected signed profile recovery response")
	}
	_, err = sgp22.InvokeAPDU(c.APDU, &sgp22v3.VerifyProfileRecoveryRequest{Signed4: recovery.signed, Signature4: recovery.signature})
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
	result, installErr := c.downloadProfile(ctx, &code, opts, rpm)
	if result != nil && result.Installation != nil && result.Installation.Valid() == nil &&
		(installErr == nil || errors.Is(installErr, ErrNotificationPending) || errors.Is(installErr, ErrFollowupRPM)) {
		removeErr := store.Remove(context.WithoutCancel(ctx), key, iccid.String())
		if removeErr != nil {
			return result, errors.Join(installErr, ErrRecoveryCleanup, removeErr)
		}
	}
	return result, installErr
}
