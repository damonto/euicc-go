package lpa

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	wire "github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/driver"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
	"github.com/damonto/wwan-go/apdu"
)

type RPMOptions struct {
	TargetPort *byte
	Confirm    func(context.Context, []RPMCommand) error
}

type RPMCommand struct {
	Action            RPMAction
	ICCID             string
	ProfileOwnerOID   string
	RequestedTags     []bertlv.Tag
	MetadataUpdates   []RPMMetadataUpdate
	DeletedTags       []bertlv.Tag
	ProfileName       string
	Policy            sgp22.ProfilePolicyRules
	Strong            bool
	ContinueOnFailure bool
}
type RPMResult struct {
	Commands     []RPMCommand
	Outcomes     []RPMOutcome
	SignedResult []byte
}

// RunRPM retrieves and executes successive packages while the managing SM-DP+ indicates rpmPending.
func (c *Client) RunRPM(ctx context.Context, ac *ActivationCode, device DeviceInfo, opts RPMOptions) ([]RPMResult, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	if ac == nil {
		var err error
		ac, err = c.defaultActivationCode(ctx)
		if err != nil {
			return nil, err
		}
	}
	if _, err := ac.MarshalText(); err != nil {
		return nil, err
	}
	address := *ac.SMDP
	oid := ac.OID
	var results []RPMResult
	indicator := ac.CIIndicator
	matching := ac.MatchingID
	for {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		req, err := c.authenticationRequest(ctx, &address, oid, matching, device, indicator)
		if err != nil {
			return results, err
		}
		req.Operation = sgp22v3.OperationRPM
		source := uint64(0)
		if matching != "" {
			source = 1
		}
		req.MatchingIDSource = bertlv.NewValue(bertlv.ContextSpecific.Primitive(source), nil)
		response, err := req.authenticate(ctx)
		if err != nil {
			return results, err
		}
		result, nextCI, err := response.executeRPM(ctx, opts)
		if result != nil {
			results = append(results, *result)
		}
		if err != nil || nextCI == "" {
			return results, err
		}
		indicator = nextCI
		matching = ""
	}
}

func rpmCommands(pkg *bertlv.TLV) ([]RPMCommand, error) {
	if pkg == nil || len(pkg.Children) == 0 {
		return nil, errors.New("missing RPM commands")
	}
	raw, err := pkg.Bytes()
	if err != nil {
		return nil, err
	}
	if len(raw) > 1061 {
		return nil, errors.New("oversize RPM package")
	}
	actions := [...]RPMAction{RPMEnable, RPMDisable, RPMDelete, RPMList, RPMUpdateMetadata, RPMContactPCMP}
	var commands []RPMCommand
	var enabled, disabled bool
	for index, seq := range pkg.Children {
		if !hasTag(seq, bertlv.Universal.Constructed(16)) {
			return nil, sgp22.ErrUnexpectedTag
		}
		fields := seq.Children
		cmd := RPMCommand{}
		if len(fields) > 0 && hasTag(fields[0], bertlv.ContextSpecific.Primitive(0)) && len(fields[0].Value) == 0 {
			cmd.ContinueOnFailure = true
			fields = fields[1:]
		}
		if len(fields) != 1 {
			return nil, sgp22.ErrUnexpectedTag
		}
		detail := fields[0]
		for index, action := range actions {
			if hasTag(detail, bertlv.ContextSpecific.Constructed(uint64(index+1))) {
				cmd.Action = action
				break
			}
		}
		if cmd.Action == "" {
			return nil, sgp22.ErrUnexpectedTag
		}
		if cmd.Action == RPMContactPCMP && index != len(pkg.Children)-1 {
			return nil, errors.New("another RPM command follows Contact PCMP")
		}
		cmd.Strong = cmd.Action == RPMDelete
		if err := cmd.decodeDetails(detail.Children); err != nil {
			return nil, err
		}
		switch cmd.Action {
		case RPMEnable:
			if enabled {
				return nil, errors.New("multiple RPM enable commands")
			}
			enabled = true
		case RPMDisable:
			if enabled || disabled {
				return nil, errors.New("RPM disable out of order")
			}
			disabled = true
		}
		commands = append(commands, cmd)
	}
	return commands, nil
}

var errLPRUnsupported = errors.New("LPA proxy unavailable")

// executeRPM returns the CI indicator for the next RPM session when one is pending.
func (session *authenticatedSession) executeRPM(ctx context.Context, opts RPMOptions) (*RPMResult, string, error) {
	authorization, ok := session.operation.(rpmAuthorization)
	if !ok {
		return nil, "", session.cancel(ctx, sgp22v3.CancelSessionReasonSessionAborted, errors.New("expected RPM package"))
	}
	signed := authorization.signed
	packages := signed.Find(bertlv.ContextSpecific.Constructed(1))
	pending := signed.Find(bertlv.ContextSpecific.Primitive(2))
	if len(packages) != 1 || len(pending) > 1 || len(pending) == 1 && len(pending[0].Value) != 0 {
		return nil, "", session.cancel(ctx, sgp22v3.CancelSessionReasonInvalidRPMPackage, errors.New("invalid signed RPM package fields"))
	}
	commands, err := rpmCommands(packages[0])
	if err != nil {
		reason := sgp22v3.CancelSessionReasonInvalidRPMPackage
		if errors.Is(err, errLPRUnsupported) {
			reason = sgp22v3.CancelSessionReasonLPRNotSupported
		}
		return nil, "", session.cancel(ctx, reason, err)
	}
	for i, cmd := range commands {
		if cmd.ICCID == "" {
			continue
		}
		id, err := sgp22.NewICCID(cmd.ICCID)
		if err != nil {
			return nil, "", session.cancel(ctx, sgp22v3.CancelSessionReasonInvalidRPMPackage, err)
		}
		profile, err := session.client.selectedProfile(ctx, id, sgp22.TagProfilePolicyRules)
		if errors.Is(err, sgp22.ErrICCIDNotFound) {
			continue
		}
		if err != nil {
			return nil, "", session.cancel(ctx, sgp22.CancelSessionReasonUndefined, err)
		}
		commands[i].ProfileName = profile.ProfileName
		commands[i].Policy = profile.ProfilePolicyRules
	}
	if opts.Confirm == nil {
		return nil, "", session.cancel(ctx, sgp22.CancelSessionReasonEndUserRejection, ErrRejected)
	}
	if err := opts.Confirm(ctx, slices.Clone(commands)); err != nil {
		return nil, "", session.cancel(ctx, downloadCancelReason(err), err)
	}
	if err := ctx.Err(); err != nil {
		return nil, "", session.cancel(ctx, downloadCancelReason(err), err)
	}
	cardReq := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(68), signed, authorization.signature)
	// A preceding disable selects the newly vacated port for the enable.
	if opts.TargetPort != nil && rpmSelectsPort(commands) {
		mode, highest, _ := session.client.portConfiguration()
		if *opts.TargetPort > highest || mode != iso7816.MEPA1 && mode != iso7816.MEPB || mode == iso7816.MEPA1 && *opts.TargetPort == 0 {
			return nil, "", session.cancel(ctx, sgp22v3.CancelSessionReasonSessionAborted, iso7816.ErrPortUnavailable)
		}
		cardReq.Children = append(cardReq.Children, bertlv.NewValue(bertlv.Universal.Primitive(2), []byte{*opts.TargetPort}))
	}
	result, err := session.client.managementAPDU(ctx, cardReq)
	if err != nil {
		err = cardWriteError(err)
		if errors.Is(err, ErrStateUncertain) {
			return nil, "", err
		}
		var status apdu.StatusError
		if errors.As(err, &status) {
			return nil, "", session.cancel(ctx, sgp22v3.CancelSessionReasonLoadRPMPackageError, err)
		}
		if errors.Is(err, driver.ErrCommandNotSent) {
			return nil, "", session.cancel(ctx, downloadCancelReason(err), err)
		}
		return nil, "", err
	}
	out, n, executionErr := decodeRPMResult(result, session.id, commands)
	if n == nil {
		return out, "", OperationError{Execution: cardWriteError(executionErr)}.err()
	}
	if !strings.EqualFold(n.Notification.Address, session.address.Host) {
		return out, "", &OperationError{Execution: errors.Join(ErrStateUncertain, executionErr, errors.New("RPM notification recipient mismatch"))}
	}
	failures := OperationError{Execution: executionErr}
	if err = session.client.deliverNotifications(ctx, n); err != nil {
		failures.Notification = err
		return out, "", failures.err()
	}
	if len(pending) == 1 {
		return out, authorization.pendingCI, failures.err()
	}
	return out, "", failures.err()
}

func rpmSelectsPort(commands []RPMCommand) bool {
	for _, cmd := range commands {
		switch cmd.Action {
		case RPMDisable:
			return false
		case RPMEnable:
			return true
		}
	}
	return false
}

func (c *Client) managementAPDU(ctx context.Context, request *bertlv.TLV) (*bertlv.TLV, error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(driver.ErrCommandNotSent, err)
	}
	raw, err := request.Bytes()
	if err != nil {
		return nil, errors.Join(driver.ErrCommandNotSent, err)
	}
	data, err := c.APDU.TransmitRaw(ctx, raw)
	if err != nil {
		return nil, err
	}
	var response bertlv.TLV
	if err = response.UnmarshalBinary(data); err != nil {
		return nil, err
	}
	if !response.Tag.Equal(request.Tag) || len(response.Children) != 1 {
		return nil, sgp22.ErrUnexpectedTag
	}
	if code := response.First(bertlv.ContextSpecific.Primitive(1)); code != nil {
		var n int
		if err := code.UnmarshalValue(wire.UnmarshalInt(&n)); err != nil {
			return nil, err
		}
		return nil, &sgp22.CardOperationError{Operation: response.Tag, Code: n}
	}
	return &response, nil
}

func checkedID(signed *bertlv.TLV, id []byte) bool {
	field := signed.First(bertlv.ContextSpecific.Primitive(0))
	return field != nil && len(id) > 0 && bytes.Equal(id, field.Value)
}

func (c *Client) managementAuth(ctx context.Context, address string, allowed []byte, device DeviceInfo, kind sgp22v3.AuthenticationContext, iccid sgp22.ICCID, eid, tac []byte) (*authenticatedSession, error) {
	u := &url.URL{Scheme: "https", Host: address}
	req, err := c.authenticationRequest(ctx, u, "", "", device, strings.ToUpper(hex.EncodeToString(allowed)))
	if err != nil {
		return nil, err
	}
	req.ContextKind = kind
	req.ICCID = iccid
	req.TargetEID = eid
	req.TargetTAC = tac
	return req.authenticate(ctx)
}
