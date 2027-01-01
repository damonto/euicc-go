package lpa

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/damonto/euicc-go/bertlv"
	wire "github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func (transfer profileTransfer) authorize(ctx context.Context, config *sgp22.DeviceChangeConfiguration) (*authenticatedSession, error) {
	var targetEID, targetTAC []byte
	if config.EIDRequired {
		eid := transfer.opts.TargetEID
		if len(eid) != 32 || strings.Trim(eid, "0123456789") != "" {
			return nil, errors.New("destination EID required")
		}
		targetEID, _ = hex.DecodeString(eid)
	}
	if config.TACRequired {
		var err error
		targetTAC, err = sgp22.NewTAC(transfer.opts.TargetTAC)
		if err != nil {
			return nil, err
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reply, err := transfer.client.managementAuth(ctx, config.SMDPAddress, config.AllowedCI, transfer.opts.Device, sgp22v3.ContextDeviceChange, transfer.iccid, targetEID, targetTAC)
		if err != nil {
			return nil, err
		}
		wait, ok := reply.operation.(deviceChangeWait)
		if !ok {
			return reply, nil
		}
		if err := reply.waitForTransfer(ctx, wait); err != nil {
			return nil, err
		}
	}
}

func (session *authenticatedSession) prepareDeviceChange(ctx context.Context, profile *sgp22.ProfileInfo, opts TransferOptions) (*bertlv.TLV, error) {
	change, ok := session.operation.(deviceChangeAuthorization)
	if !ok {
		return nil, session.cancel(ctx, sgp22.CancelSessionReasonUndefined, errors.New("unexpected transfer response"))
	}
	var message *sgp22v3.LocalisedTextMessage
	if raw := change.providerMessage; raw != nil {
		if !raw.Tag.Equal(bertlv.ContextSpecific.Constructed(1)) && !raw.Tag.Equal(bertlv.Universal.Constructed(16)) {
			return nil, session.cancel(ctx, sgp22.CancelSessionReasonUndefined, sgp22.ErrUnexpectedTag)
		}
		message = new(sgp22v3.LocalisedTextMessage)
		if err := message.UnmarshalBERTLV(raw); err != nil {
			return nil, session.cancel(ctx, sgp22.CancelSessionReasonUndefined, err)
		}
	}
	if err := opts.Confirm(ctx, profile, (*sgp22.LocalisedTextMessage)(message)); err != nil {
		return nil, session.cancel(ctx, downloadCancelReason(err), err)
	}
	prepare := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(77), change.signed, change.signature)
	credential := prepareDownloadRequest{Signed2: change.signed, TransactionID: session.id}
	required, err := credential.NeedConfirmationCode()
	if err != nil {
		return nil, session.cancel(ctx, sgp22.CancelSessionReasonUndefined, err)
	}
	if required {
		if err := session.collectCode(ctx, opts.GetConfirmationCode, &credential); err != nil {
			return nil, err
		}
		hash, err := credential.HashedConfirmationCode()
		if err != nil {
			return nil, session.cancel(ctx, sgp22.CancelSessionReasonPostponed, err)
		}
		prepare.Children = append(prepare.Children, bertlv.NewValue(bertlv.Universal.Primitive(4), hash))
	}
	if err := ctx.Err(); err != nil {
		return nil, session.cancel(ctx, downloadCancelReason(err), err)
	}
	proof, err := session.client.managementAPDU(ctx, prepare)
	if err != nil {
		return nil, err
	}
	success := proof.First(bertlv.ContextSpecific.Constructed(0))
	if !checkedID(success.First(bertlv.Universal.Constructed(16)), session.id) || !validSignature(success.First(bertlv.Application.Primitive(55))) {
		return nil, errors.New("card refused transfer preparation")
	}
	return proof, nil
}

func (session rspSession) confirmDeviceChange(ctx context.Context, proof *bertlv.TLV) (*sgp22v3.ES9ConfirmDeviceChangeResponse, error) {
	confirm, err := sgp22.InvokeHTTP(ctx, session.client.HTTP, session.address, &sgp22v3.ES9ConfirmDeviceChangeRequest{TransactionID: session.id, Response: proof})
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(confirm.TransactionID, session.id) || !checkedID(confirm.Signed5, session.id) || !validSignature(confirm.Signature5) {
		return nil, errors.New("invalid transfer confirmation")
	}
	return confirm, nil
}

func (session rspSession) waitForTransfer(ctx context.Context, reply deviceChangeWait) error {
	verified, err := session.client.managementAPDU(ctx, bertlv.NewChildren(bertlv.ContextSpecific.Constructed(96), reply.signed, reply.signature))
	if err != nil {
		return err
	}
	if ok := verified.First(bertlv.ContextSpecific.Primitive(0)); ok == nil || len(ok.Value) != 0 {
		return errors.New("card did not verify polling response")
	}
	retry := reply.signed.First(bertlv.ContextSpecific.Constructed(0))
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
		resp, err := sgp22.InvokeHTTP(ctx, session.client.HTTP, session.address, &sgp22v3.ES9CheckProgressRequest{SessionID: sid.Value})
		if err != nil {
			return err
		}
		if resp.RetryDelay == nil {
			return nil
		}
		delay = *resp.RetryDelay
	}
}
