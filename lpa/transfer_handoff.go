package lpa

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

func (transfer profileTransfer) resumeHandoff(ctx context.Context, handoff TransferHandoff) (*ActivationCode, error) {
	var profile *sgp22.ProfileInfo
	if handoff.DeleteStoredProfile {
		current, err := transfer.sourceProfile(ctx)
		if err != nil && !errors.Is(err, sgp22.ErrICCIDNotFound) {
			return nil, err
		}
		profile = current
	}
	forConsent := profile
	if forConsent == nil {
		forConsent = &sgp22.ProfileInfo{ICCID: bytes.Clone(transfer.iccid)}
	}
	if err := transfer.opts.Confirm(ctx, forConsent, nil); err != nil {
		return nil, err
	}
	return transfer.finishHandoff(ctx, handoff, profile)
}

func (transfer profileTransfer) useStoredCode(ctx context.Context, profile *sgp22.ProfileInfo) (*ActivationCode, error) {
	config := profile.V3.DeviceChangeConfiguration
	var code ActivationCode
	if err := code.UnmarshalText([]byte(config.ActivationCode)); err != nil {
		return nil, err
	}
	if err := transfer.opts.Confirm(ctx, profile, nil); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !config.DeleteOldProfile {
		return &code, nil
	}
	handoff := TransferHandoff{ActivationCode: config.ActivationCode, DeleteStoredProfile: true}
	if err := transfer.saveHandoff(ctx, handoff); err != nil {
		return nil, err
	}
	return transfer.finishHandoff(ctx, handoff, profile)
}

func (transfer profileTransfer) saveHandoff(ctx context.Context, handoff TransferHandoff) error {
	return transfer.opts.Handoff.SaveHandoff(ctx, transfer.eid, transfer.iccid.String(), handoff)
}

func (transfer profileTransfer) verifiedHandoff(verified *bertlv.TLV, address string, allowedCI []byte) (TransferHandoff, error) {
	data := verified.First(bertlv.ContextSpecific.Constructed(0))
	id := data.First(sgp22.TagICCID)
	ac := data.First(bertlv.ContextSpecific.Primitive(0))
	if id == nil || !bytes.Equal(id.Value, transfer.iccid) || ac == nil {
		return TransferHandoff{}, errors.New("invalid verified device change data")
	}
	var code ActivationCode
	if err := code.UnmarshalText(ac.Value); err != nil {
		return TransferHandoff{}, err
	}
	handoff := TransferHandoff{ActivationCode: string(ac.Value)}
	if data.First(bertlv.ContextSpecific.Primitive(4)) != nil {
		until := data.First(bertlv.ContextSpecific.Primitive(5))
		if until == nil {
			return TransferHandoff{}, errors.New("missing recovery validity period")
		}
		expires, err := time.Parse("20060102150405Z", string(until.Value))
		if err != nil {
			return TransferHandoff{}, err
		}
		handoff.Recovery = &RecoveryRecord{EID: transfer.eid, ICCID: transfer.iccid.String(), SMDPAddress: address, AllowedCI: allowedCI, ExpiresAt: expires}
	}
	return handoff, nil
}

func (transfer profileTransfer) finishHandoff(ctx context.Context, handoff TransferHandoff, profile *sgp22.ProfileInfo) (*ActivationCode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var code ActivationCode
	if err := code.UnmarshalText([]byte(handoff.ActivationCode)); err != nil {
		return nil, err
	}
	if handoff.DeleteStoredProfile && profile != nil {
		if err := transfer.deleteSource(ctx, profile, handoff.ActivationCode); err != nil {
			return nil, err
		}
	}
	if record := handoff.Recovery; record != nil {
		if transfer.opts.Store == nil || record.EID != transfer.eid || record.ICCID != transfer.iccid.String() {
			return nil, errors.New("invalid handoff recovery record")
		}
		if err := transfer.opts.Store.Save(ctx, *record); err != nil {
			return nil, err
		}
	}
	if err := transfer.client.SendNotifications(ctx); err != nil {
		return nil, errors.Join(ErrNotificationPending, err)
	}
	cleanup, cancel := cleanupContext(ctx)
	defer cancel()
	if err := transfer.opts.Handoff.RemoveHandoff(cleanup, transfer.eid, transfer.iccid.String()); err != nil {
		return nil, err
	}
	return &code, nil
}

func (transfer profileTransfer) deleteSource(ctx context.Context, profile *sgp22.ProfileInfo, activationCode string) error {
	config := profile.V3.DeviceChangeConfiguration
	if config == nil || !config.DeleteOldProfile || config.ActivationCode != activationCode {
		return errors.New("source profile transfer configuration changed")
	}
	if profile.ProfilePolicyRules.DeletionNotAllowed || (profile.ProfileState == sgp22.ProfileEnabled && profile.ProfilePolicyRules.DisablingNotAllowed) {
		return sgp22.ErrPolicyNotAllowed
	}
	switch profile.ProfileState {
	case sgp22.ProfileEnabled:
		if err := transfer.client.DisableProfile(ctx, transfer.iccid, false); err != nil {
			return err
		}
	case sgp22.ProfileDisabled:
	default:
		return errors.New("unknown state of source profile")
	}
	// A preceding attempt may have stopped after disabling the profile.
	if err := transfer.client.SendNotifications(ctx); err != nil {
		return errors.Join(ErrNotificationPending, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return transfer.client.DeleteProfile(ctx, transfer.iccid)
}
