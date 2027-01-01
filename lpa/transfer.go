package lpa

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type TransferOptions struct {
	Device               DeviceInfo
	TargetEID, TargetTAC string
	Confirm              func(context.Context, *sgp22.ProfileInfo, *sgp22.LocalisedTextMessage) error
	GetConfirmationCode  func(context.Context) (string, error)
	Store                RecoveryStore
	Handoff              TransferHandoffStore
}

// TransferHandoff is private source-device state. For a stored activation code,
// persist the deletion requirement before changing the card. For an online
// transfer, persist the verified code and its recovery information together.
type TransferHandoff struct {
	AwaitingVerification bool            `json:"awaiting_verification,omitempty"`
	ActivationCode       string          `json:"activation_code"`
	DeleteStoredProfile  bool            `json:"delete_stored_profile,omitempty"`
	Recovery             *RecoveryRecord `json:"recovery,omitempty"`
}

// TransferHandoffStore retains a verified activation code while source-side
// notifications are outstanding. LoadHandoff returns fs.ErrNotExist for a new transfer.
type TransferHandoffStore interface {
	SaveHandoff(ctx context.Context, eid, iccid string, handoff TransferHandoff) error
	LoadHandoff(ctx context.Context, eid, iccid string) (TransferHandoff, error)
	RemoveHandoff(ctx context.Context, eid, iccid string) error
}

type profileTransfer struct {
	client *Client
	opts   TransferOptions
	eid    string
	iccid  sgp22.ICCID
}

// TransferProfile authorizes migration on the source eUICC. Use the returned
// activation code on the destination only after deletion notifications are acknowledged.
func (c *Client) TransferProfile(ctx context.Context, iccid sgp22.ICCID, opts TransferOptions) (*ActivationCode, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	if opts.Confirm == nil {
		return nil, ErrRejected
	}
	if opts.Handoff == nil {
		return nil, errors.New("device change requires a handoff store")
	}
	eid, err := c.EID(ctx)
	if err != nil {
		return nil, err
	}
	transfer := profileTransfer{client: c, opts: opts, eid: fmt.Sprintf("%X", eid), iccid: iccid}
	return transfer.run(ctx)
}

func (transfer profileTransfer) sourceProfile(ctx context.Context) (*sgp22.ProfileInfo, error) {
	return transfer.client.selectedProfile(ctx, transfer.iccid, sgp22v3.TagDeviceChangeConfiguration, sgp22.TagProfilePolicyRules)
}

func (transfer profileTransfer) run(ctx context.Context) (*ActivationCode, error) {
	pending, loadErr := transfer.opts.Handoff.LoadHandoff(ctx, transfer.eid, transfer.iccid.String())
	switch {
	case loadErr == nil && !pending.AwaitingVerification:
		return transfer.resumeHandoff(ctx, pending)
	case loadErr != nil && !errors.Is(loadErr, fs.ErrNotExist):
		return nil, loadErr
	}
	profile, err := transfer.sourceProfile(ctx)
	if err != nil {
		// BF4B may delete the source in the same command that discloses the decrypted code.
		if loadErr == nil && errors.Is(err, sgp22.ErrICCIDNotFound) {
			return nil, errors.Join(ErrStateUncertain, errors.New("source profile was removed before its device change response was saved; contact the managing SM-DP+"))
		}
		return nil, err
	}
	config := profile.V3.DeviceChangeConfiguration
	if config == nil {
		return nil, errors.New("profile has no device change configuration")
	}
	if config.ActivationCode != "" {
		return transfer.useStoredCode(ctx, profile)
	}
	if transfer.opts.Store == nil {
		return nil, errors.New("device change requires a recovery store")
	}
	session, err := transfer.authorize(ctx, config)
	if err != nil {
		return nil, err
	}
	proof, err := session.prepareDeviceChange(ctx, profile, transfer.opts)
	if err != nil {
		return nil, err
	}
	confirm, err := session.confirmDeviceChange(ctx, proof)
	if err != nil {
		return nil, err
	}
	return transfer.verifyAndSave(ctx, profile, session.address.Host, confirm)
}

func (transfer profileTransfer) verifyAndSave(ctx context.Context, profile *sgp22.ProfileInfo, address string, confirm *sgp22v3.ES9ConfirmDeviceChangeResponse) (*ActivationCode, error) {
	// Keep the in-flight record until the verified response has replaced it atomically.
	if err := transfer.saveHandoff(ctx, TransferHandoff{AwaitingVerification: true}); err != nil {
		return nil, err
	}
	if profile.ProfileState == sgp22.ProfileEnabled {
		if err := transfer.client.DisableProfile(ctx, transfer.iccid, false); err != nil {
			return nil, err
		}
	}
	verified, err := transfer.client.verifyDeviceChange(ctx, transfer.iccid, confirm)
	if err != nil {
		return nil, err
	}
	handoff, err := transfer.verifiedHandoff(verified, address, profile.V3.DeviceChangeConfiguration.AllowedCI)
	if err != nil {
		return nil, errors.Join(ErrStateUncertain, err)
	}
	cleanup, cancel := cleanupContext(ctx)
	err = transfer.saveHandoff(cleanup, handoff)
	cancel()
	if err != nil {
		return nil, errors.Join(ErrStateUncertain, err)
	}
	return transfer.finishHandoff(ctx, handoff, nil)
}

// VerifyDeviceChange can delete the source profile. Only the explicit
// profileNotInDisabledState result leaves the session open for a retry (§5.7.27).
func (c *Client) verifyDeviceChange(ctx context.Context, iccid sgp22.ICCID, confirm *sgp22v3.ES9ConfirmDeviceChangeResponse) (*bertlv.TLV, error) {
	const profileNotInDisabledState = 8
	request := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(75), confirm.Signed5, confirm.Signature5)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	verified, err := c.managementAPDU(ctx, request)
	var cardErr *sgp22.CardOperationError
	if errors.As(err, &cardErr) && cardErr.Code == profileNotInDisabledState {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := c.DisableProfile(ctx, iccid, false); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		verified, err = c.managementAPDU(ctx, request)
	}
	return verified, cardWriteError(err)
}
