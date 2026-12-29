package lpa

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/damonto/euicc-go/bertlv"
	wire "github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type TransferOptions struct {
	Device               DeviceInfo
	TargetEID, TargetTAC string
	Confirm              func(context.Context, *sgp22v3.ProfileInfo, *sgp22v3.LocalisedTextMessage) error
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

// TransferProfile authorizes migration on the source eUICC. Use the returned
// activation code on the destination only after deletion notifications are acknowledged.
func (c Client) TransferProfile(ctx context.Context, iccid sgp22.ICCID, opts TransferOptions) (*ActivationCode, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	if opts.Confirm == nil {
		return nil, ErrRejected
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	if opts.Handoff == nil {
		return nil, errors.New("device change requires a handoff store")
	}
	eid, err := c.EID()
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%X", eid)
	pending, err := opts.Handoff.LoadHandoff(ctx, key, iccid.String())
	if err == nil && pending.AwaitingVerification {
		// BF4B may delete the source in the same command that discloses the
		// decrypted code. A lost response cannot be reconstructed locally.
		_, lookupErr := c.selectedProfile(iccid)
		if errors.Is(lookupErr, sgp22.ErrICCIDNotFound) {
			return nil, errors.Join(ErrStateUncertain, errors.New("source profile was removed before its device change response was saved; contact the managing SM-DP+"))
		}
		if lookupErr != nil {
			return nil, lookupErr
		}
		// The source still exists. Restart authentication and obtain consent
		// for a new transfer instead of replaying a possibly consumed session.
	} else if err == nil {
		var profile *sgp22v3.ProfileInfo
		if pending.DeleteStoredProfile {
			current, err := c.selectedProfile(iccid, sgp22v3.TagDeviceChangeConfiguration, sgp22.TagProfilePolicyRules)
			if err != nil && !errors.Is(err, sgp22.ErrICCIDNotFound) {
				return nil, err
			}
			profile = current
		}
		forConsent := profile
		if forConsent == nil {
			forConsent = &sgp22v3.ProfileInfo{ProfileFields: sgp22v3.ProfileFields{ICCID: bytes.Clone(iccid)}}
		}
		if err := opts.Confirm(ctx, forConsent, nil); err != nil {
			return nil, err
		}
		return c.finishHandoff(ctx, opts, key, iccid, pending, profile)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	profile, err := c.selectedProfile(iccid, sgp22v3.TagDeviceChangeConfiguration, sgp22.TagProfilePolicyRules)
	if err != nil {
		return nil, err
	}
	config := profile.DeviceChangeConfiguration
	if config == nil {
		return nil, errors.New("profile has no device change configuration")
	}
	var code ActivationCode
	if config.ActivationCode != "" {
		if err = code.UnmarshalText([]byte(config.ActivationCode)); err != nil {
			return nil, err
		}
		if err = opts.Confirm(ctx, profile, nil); err != nil {
			return nil, err
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if config.DeleteOldProfile {
			handoff := TransferHandoff{ActivationCode: config.ActivationCode, DeleteStoredProfile: true}
			if err = opts.Handoff.SaveHandoff(ctx, key, iccid.String(), handoff); err != nil {
				return nil, err
			}
			return c.finishHandoff(ctx, opts, key, iccid, handoff, profile)
		}
		return &code, nil
	}
	var targetEID, targetTAC []byte
	if config.EIDRequired {
		if len(opts.TargetEID) != 32 || strings.Trim(opts.TargetEID, "0123456789") != "" {
			return nil, errors.New("destination EID required")
		}
		targetEID, err = hex.DecodeString(opts.TargetEID)
		if err != nil {
			return nil, err
		}
	}
	if config.TACRequired {
		targetTAC, err = sgp22.NewTAC(opts.TargetTAC)
		if err != nil {
			return nil, err
		}
	}
	if opts.Store == nil {
		return nil, errors.New("device change requires a recovery store")
	}
	addr := &url.URL{Scheme: "https", Host: config.SMDPAddress}
	var reply *sgp22v3.ES9AuthenticateClientResponse
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reply, err = c.managementAuth(addr.Host, config.AllowedCI, opts.Device, 1, iccid, targetEID, targetTAC)
		if err != nil {
			return nil, err
		}
		if reply.Kind != sgp22v3.AuthenticationWaiting {
			break
		}
		if err = c.waitForTransfer(ctx, addr, reply); err != nil {
			return nil, err
		}
	}
	session := c.session(addr, reply)
	if reply.Kind != sgp22v3.AuthenticationDeviceChange || !checkedID(reply.Signed4, session.id) {
		return nil, session.cancel(sgp22.CancelSessionReasonUndefined, errors.New("unexpected transfer response"))
	}
	var message *sgp22v3.LocalisedTextMessage
	if raw := reply.ServiceProviderMessageForDC; raw != nil {
		message = new(sgp22v3.LocalisedTextMessage)
		if !raw.Tag.Equal(bertlv.ContextSpecific.Constructed(1)) && !raw.Tag.Equal(bertlv.Universal.Constructed(16)) {
			return nil, session.cancel(sgp22.CancelSessionReasonUndefined, sgp22.ErrUnexpectedTag)
		}
		if err := message.UnmarshalBERTLV(raw); err != nil {
			return nil, session.cancel(sgp22.CancelSessionReasonUndefined, err)
		}
	}
	if err = opts.Confirm(ctx, profile, message); err != nil {
		return nil, session.cancel(downloadCancelReason(err), err)
	}
	prepare := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(77), reply.Signed4, reply.Signature4)
	credential := sgp22v3.PrepareDownloadRequest{Signed2: reply.Signed4, TransactionID: session.id}
	required, err := credential.NeedConfirmationCode()
	if err != nil {
		return nil, session.cancel(sgp22.CancelSessionReasonUndefined, err)
	}
	if required {
		if opts.GetConfirmationCode == nil {
			return nil, session.cancel(sgp22.CancelSessionReasonPostponed, errors.New("confirmation code required"))
		}
		value, err := opts.GetConfirmationCode(ctx)
		if err != nil {
			return nil, session.cancel(downloadCancelReason(err), err)
		}
		credential.ConfirmationCode = []byte(value)
		hash, err := credential.HashedConfirmationCode()
		if err != nil {
			return nil, session.cancel(sgp22.CancelSessionReasonPostponed, err)
		}
		prepare.Children = append(prepare.Children, bertlv.NewValue(bertlv.Universal.Primitive(4), hash))
	}
	if err = ctx.Err(); err != nil {
		return nil, session.cancel(downloadCancelReason(err), err)
	}
	proof, err := c.managementAPDU(prepare)
	if err != nil {
		return nil, err
	}
	success := proof.First(bertlv.ContextSpecific.Constructed(0))
	if !checkedID(success.First(bertlv.Universal.Constructed(16)), session.id) || !validSignature(success.First(bertlv.Application.Primitive(55))) {
		return nil, errors.New("card refused transfer preparation")
	}
	confirm, err := sgp22.InvokeHTTP(c.HTTP, addr, &sgp22v3.ES9ConfirmDeviceChangeRequest{TransactionID: session.id, Response: proof})
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(confirm.TransactionID, session.id) || !checkedID(confirm.Signed5, session.id) || !validSignature(confirm.Signature5) {
		return nil, errors.New("invalid transfer confirmation")
	}
	// Check durable storage before an irreversible card operation. Keep the
	// in-flight record until the verified response has replaced it atomically.
	if err := opts.Handoff.SaveHandoff(ctx, key, iccid.String(), TransferHandoff{AwaitingVerification: true}); err != nil {
		return nil, err
	}
	if profile.ProfileState == sgp22.ProfileEnabled {
		if err := c.DisableProfile(iccid, false); err != nil {
			return nil, errors.Join(ErrStateUncertain, err)
		}
	}
	verified, err := c.verifyDeviceChange(ctx, iccid, confirm)
	if err != nil {
		return nil, err
	}
	data := verified.First(bertlv.ContextSpecific.Constructed(0))
	id := data.First(sgp22.TagICCID)
	ac := data.First(bertlv.ContextSpecific.Primitive(0))
	if id == nil || !bytes.Equal(id.Value, iccid) || ac == nil {
		return nil, errors.Join(ErrStateUncertain, errors.New("invalid verified device change data"))
	}
	if err = code.UnmarshalText(ac.Value); err != nil {
		return nil, errors.Join(ErrStateUncertain, err)
	}
	handoff := TransferHandoff{ActivationCode: string(ac.Value)}
	if data.First(bertlv.ContextSpecific.Primitive(4)) != nil {
		until := data.First(bertlv.ContextSpecific.Primitive(5))
		if until == nil {
			return nil, errors.Join(ErrStateUncertain, errors.New("missing recovery validity period"))
		}
		expires, err := time.Parse("20060102150405Z", string(until.Value))
		if err != nil {
			return nil, errors.Join(ErrStateUncertain, err)
		}
		handoff.Recovery = &RecoveryRecord{EID: key, ICCID: iccid.String(), SMDPAddress: addr.Host, AllowedCI: config.AllowedCI, ExpiresAt: expires}
	}
	if err := opts.Handoff.SaveHandoff(context.WithoutCancel(ctx), key, iccid.String(), handoff); err != nil {
		return nil, errors.Join(ErrStateUncertain, err)
	}
	return c.finishHandoff(ctx, opts, key, iccid, handoff, nil)
}

// VerifyDeviceChange can delete the source profile. Only the explicit
// profileNotInDisabledState result leaves the session open for a retry (§5.7.27).
func (c *Client) verifyDeviceChange(ctx context.Context, iccid sgp22.ICCID, confirm *sgp22v3.ES9ConfirmDeviceChangeResponse) (*bertlv.TLV, error) {
	request := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(75), confirm.Signed5, confirm.Signature5)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	verified, err := c.managementAPDU(request)
	var cardErr *sgp22.CardOperationError
	if errors.As(err, &cardErr) && cardErr.Code == 8 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := c.DisableProfile(iccid, false); err != nil {
			return nil, errors.Join(ErrStateUncertain, err)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		verified, err = c.managementAPDU(request)
	}
	if err != nil && !errors.As(err, &cardErr) {
		return nil, errors.Join(ErrStateUncertain, err)
	}
	return verified, err
}

func (c *Client) finishHandoff(ctx context.Context, opts TransferOptions, eid string, iccid sgp22.ICCID, handoff TransferHandoff, profile *sgp22v3.ProfileInfo) (*ActivationCode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var code ActivationCode
	if err := code.UnmarshalText([]byte(handoff.ActivationCode)); err != nil {
		return nil, err
	}
	if handoff.DeleteStoredProfile && profile != nil {
		config := profile.DeviceChangeConfiguration
		if config == nil || !config.DeleteOldProfile || config.ActivationCode != handoff.ActivationCode {
			return nil, errors.New("source profile transfer configuration changed")
		}
		if profile.ProfilePolicyRules.DeletionNotAllowed || (profile.ProfileState == sgp22.ProfileEnabled && profile.ProfilePolicyRules.DisablingNotAllowed) {
			return nil, sgp22.ErrPolicyNotAllowed
		}
		switch profile.ProfileState {
		case sgp22.ProfileEnabled:
			if err := c.DisableProfile(iccid, false); err != nil {
				return nil, errors.Join(ErrStateUncertain, err)
			}
		case sgp22.ProfileDisabled:
		default:
			return nil, errors.New("unknown state of source profile")
		}
		// A preceding attempt may have stopped after disabling the profile.
		if err := c.SendNotifications(); err != nil {
			return nil, errors.Join(ErrNotificationPending, err)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := c.DeleteProfile(iccid); err != nil {
			return nil, errors.Join(ErrStateUncertain, err)
		}
	}
	if r := handoff.Recovery; r != nil {
		if opts.Store == nil || r.EID != eid || r.ICCID != iccid.String() {
			return nil, errors.New("invalid handoff recovery record")
		}
		if err := opts.Store.Save(ctx, *r); err != nil {
			return nil, err
		}
	}
	if err := c.SendNotifications(); err != nil {
		return nil, errors.Join(ErrNotificationPending, err)
	}
	if err := opts.Handoff.RemoveHandoff(context.WithoutCancel(ctx), eid, iccid.String()); err != nil {
		return nil, err
	}
	return &code, nil
}

func (c *Client) waitForTransfer(ctx context.Context, addr *url.URL, reply *sgp22v3.ES9AuthenticateClientResponse) error {
	verified, err := c.managementAPDU(bertlv.NewChildren(bertlv.ContextSpecific.Constructed(96), reply.Signed6, reply.Signature6))
	if err != nil {
		return err
	}
	if ok := verified.First(bertlv.ContextSpecific.Primitive(0)); ok == nil || len(ok.Value) != 0 {
		return errors.New("card did not verify polling response")
	}
	retry := reply.Signed6.First(bertlv.ContextSpecific.Constructed(0))
	var delay int
	if err := retry.First(bertlv.ContextSpecific.Primitive(0)).UnmarshalValue(wire.UnmarshalInt(&delay)); err != nil {
		return err
	}
	sid := retry.First(bertlv.ContextSpecific.Primitive(1))
	if sid == nil || len(sid.Value) == 0 || len(sid.Value) > 16 {
		return errors.New("invalid device change polling ID")
	}
	for {
		if delay < 0 || int64(delay) > math.MaxInt64/int64(time.Minute) {
			return errors.New("invalid polling delay")
		}
		timer := time.NewTimer(time.Duration(delay) * time.Minute)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		resp, err := sgp22.InvokeHTTP(c.HTTP, addr, &sgp22v3.ES9CheckProgressRequest{SessionID: sid.Value})
		if err != nil {
			return err
		}
		if resp.RetryDelay == nil {
			return nil
		}
		delay = *resp.RetryDelay
	}
}
