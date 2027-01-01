package lpa

import (
	"crypto/x509"
	"errors"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
	wire "github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type RPMOutcome struct {
	Action   RPMAction
	ICCID    string
	Code     int
	Profiles []*sgp22.ProfileInfo
}

func decodeRPMResult(result *bertlv.TLV, id []byte, commands []RPMCommand) (*RPMResult, *sgp22.PendingNotification, error) {
	signed := result.First(bertlv.ContextSpecific.Constructed(0))
	if signed == nil {
		failure := result.First(bertlv.ContextSpecific.Constructed(1))
		var code int
		if !checkedID(failure, id) || failure.First(bertlv.ContextSpecific.Primitive(1)).UnmarshalValue(wire.UnmarshalInt(&code)) != nil {
			return nil, nil, sgp22.ErrUnexpectedTag
		}
		return nil, nil, &sgp22.CardOperationError{TransactionID: id, Operation: result.Tag, Code: code}
	}
	data := signed.First(bertlv.ContextSpecific.Constructed(0))
	sig := signed.First(bertlv.ContextSpecific.Primitive(1))
	if !checkedID(data, id) || sig == nil || len(sig.Value) != 64 {
		return nil, nil, errors.New("invalid signed RPM result")
	}
	var serverOID x509.OID
	if err := data.First(bertlv.Universal.Primitive(6)).UnmarshalValue(&serverOID); err != nil {
		return nil, nil, errors.New("invalid RPM receipt SM-DP+ OID")
	}
	var meta sgp22.NotificationMetadata
	if err := meta.Decode(data.First(bertlv.ContextSpecific.Constructed(47)), sgp22.NotificationEventRPMResult); err != nil {
		return nil, nil, err
	}
	if meta.ProfileManagementOperation != sgp22.NotificationEventRPMResult || len(meta.ICCID) != 0 {
		return nil, nil, errors.New("invalid RPM receipt metadata")
	}
	pending := &sgp22.PendingNotification{Notification: &meta, PendingNotification: bertlv.NewChildren(bertlv.ContextSpecific.Constructed(1), signed.Children...)}
	raw, err := result.Bytes()
	if err != nil {
		return nil, nil, err
	}
	out := &RPMResult{Commands: commands, SignedResult: raw}
	final := data.First(bertlv.ContextSpecific.Constructed(2))
	if final == nil || len(final.Children) != 1 {
		return out, nil, sgp22.ErrUnexpectedTag
	}
	if failure := final.First(bertlv.ContextSpecific.Primitive(1)); failure != nil {
		var n int
		if err := failure.UnmarshalValue(wire.UnmarshalInt(&n)); err != nil {
			return out, nil, err
		}
		return out, pending, &sgp22.CardOperationError{TransactionID: id, Operation: result.Tag, Code: n}
	}
	list := final.First(bertlv.ContextSpecific.Constructed(0))
	if list == nil || len(list.Children) == 0 || len(list.Children) > len(commands) {
		return out, nil, sgp22.ErrUnexpectedTag
	}
	var failures []error
	for i, entry := range list.Children {
		if !entry.Tag.Equal(bertlv.Universal.Constructed(16)) {
			return out, nil, sgp22.ErrUnexpectedTag
		}
		outcome := RPMOutcome{Action: commands[i].Action, ICCID: commands[i].ICCID}
		var code *bertlv.TLV
		if term := entry.First(bertlv.Universal.Primitive(2)); term != nil {
			outcome.Action = RPMTerminated
			code = term
		} else {
			switch outcome.Action {
			case RPMEnable, RPMDisable, RPMDelete:
				op := map[RPMAction]sgp22.ProfileOperation{RPMEnable: sgp22.EnableProfile, RPMDisable: sgp22.DisableProfile, RPMDelete: sgp22.DeleteProfile}[outcome.Action]
				code = entry.Select(bertlv.ContextSpecific.Constructed(uint64(op)), bertlv.ContextSpecific.Primitive(0))
			case RPMUpdateMetadata:
				code = entry.First(bertlv.ContextSpecific.Primitive(42))
			case RPMList:
				var profiles sgp22v3.ProfileInfoListResponse
				response := entry.Select(bertlv.ContextSpecific.Constructed(45), bertlv.ContextSpecific.Constructed(45))
				if response == nil {
					return out, nil, sgp22.ErrUnexpectedTag
				}
				if field := response.First(bertlv.ContextSpecific.Primitive(1)); field != nil {
					code = field
				} else {
					if err = profiles.UnmarshalBERTLV(response); err != nil {
						return out, nil, err
					}
					outcome.Profiles = commonProfiles(profiles.ProfileList)
				}
			default:
				return out, nil, sgp22.ErrUnexpectedTag
			}
			if outcome.Action != RPMList && outcome.ICCID != "" {
				field := entry.First(sgp22.TagICCID)
				if field == nil || sgp22.ICCID(field.Value).String() != outcome.ICCID {
					return out, nil, errors.New("RPM result ICCID mismatch")
				}
			}
		}
		if code != nil || outcome.Action != RPMList {
			if err := code.UnmarshalValue(wire.UnmarshalInt(&outcome.Code)); err != nil {
				return out, nil, err
			}
		}
		if outcome.Code != 0 {
			failures = append(failures, fmt.Errorf("RPM command %d (%s): card result %d", i+1, outcome.Action, outcome.Code))
		}
		out.Outcomes = append(out.Outcomes, outcome)
	}
	if len(list.Children) < len(commands) && len(failures) == 0 {
		return out, nil, errors.New("incomplete RPM execution result")
	}
	return out, pending, errors.Join(failures...)
}
