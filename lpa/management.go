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
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
	"github.com/damonto/wwan-go/apdu"
)

type RPMOptions struct {
	Device     DeviceInfo
	TargetPort *byte
	Confirm    func(context.Context, []RPMCommand) error
}

type RPMCommand struct {
	Action, ICCID     string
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
func (c Client) RunRPM(ctx context.Context, ac *ActivationCode, opts RPMOptions) ([]RPMResult, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	if ac == nil {
		var err error
		ac, err = c.defaultActivationCode()
		if err != nil {
			return nil, err
		}
	}
	if _, err := ac.MarshalText(); err != nil {
		return nil, err
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	var results []RPMResult
	indicator := ac.CIIndicator
	matching := ac.MatchingID
	for {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		req, err := c.authenticationRequest(ac.SMDP, ac.OID, matching, opts.Device, indicator)
		if err != nil {
			return results, err
		}
		req.Operation = 2
		source := uint64(0)
		if matching != "" {
			source = 1
		}
		req.MatchingIDSource = bertlv.NewValue(bertlv.ContextSpecific.Primitive(source), nil)
		response, err := c.authenticate(ac.SMDP, req)
		if err != nil {
			return results, err
		}
		result, pending, err := c.executeRPM(ctx, ac.SMDP, response, opts)
		if result != nil {
			results = append(results, *result)
		}
		if err != nil || !pending {
			return results, err
		}
		indicator = response.PendingRPMCI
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
	names := []string{"", "enable", "disable", "delete", "list", "updateMetadata", "contactPCMP"}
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
		kind := 0
		for i := 1; i < len(names); i++ {
			if hasTag(detail, bertlv.ContextSpecific.Constructed(uint64(i))) {
				kind = i
				break
			}
		}
		if kind == 0 {
			return nil, sgp22.ErrUnexpectedTag
		}
		if kind == 6 && index != len(pkg.Children)-1 {
			return nil, errors.New("another RPM command follows Contact PCMP")
		}
		cmd.Action = names[kind]
		cmd.Strong = kind == 3
		if err := cmd.decodeDetails(kind, detail.Children); err != nil {
			return nil, err
		}
		if kind == 1 {
			if enabled {
				return nil, errors.New("multiple RPM enable commands")
			}
			enabled = true
		}
		if kind == 2 {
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
var ErrStateUncertain = errors.New("card operation outcome uncertain; check card state and pending notifications")

func (c *Client) executeRPM(ctx context.Context, address *url.URL, reply *sgp22v3.ES9AuthenticateClientResponse, opts RPMOptions) (*RPMResult, bool, error) {
	session := c.session(address, reply)
	if reply.Kind != sgp22v3.AuthenticationRPM {
		return nil, false, session.cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("expected RPM package"))
	}
	signed := reply.Signed3
	if !checkedID(signed, reply.TransactionID) || !validSignature(reply.Signature3) {
		return nil, false, session.cancel(sgp22v3.CancelSessionReasonInvalidRPMPackage, errors.New("invalid signed RPM session"))
	}
	packages := signed.Find(bertlv.ContextSpecific.Constructed(1))
	pending := signed.Find(bertlv.ContextSpecific.Primitive(2))
	if len(packages) != 1 || len(pending) > 1 || len(pending) == 1 && len(pending[0].Value) != 0 {
		return nil, false, session.cancel(sgp22v3.CancelSessionReasonInvalidRPMPackage, errors.New("invalid signed RPM package fields"))
	}
	commands, err := rpmCommands(packages[0])
	if err != nil {
		reason := sgp22v3.CancelSessionReasonInvalidRPMPackage
		if errors.Is(err, errLPRUnsupported) {
			reason = sgp22v3.CancelSessionReasonLPRNotSupported
		}
		return nil, false, session.cancel(reason, err)
	}
	for i, cmd := range commands {
		if cmd.ICCID == "" {
			continue
		}
		id, err := sgp22.NewICCID(cmd.ICCID)
		if err != nil {
			return nil, false, session.cancel(sgp22v3.CancelSessionReasonInvalidRPMPackage, err)
		}
		profile, err := c.selectedProfile(id, sgp22.TagProfilePolicyRules)
		if errors.Is(err, sgp22.ErrICCIDNotFound) {
			continue
		}
		if err != nil {
			return nil, false, session.cancel(sgp22.CancelSessionReasonUndefined, err)
		}
		commands[i].ProfileName = profile.ProfileName
		commands[i].Policy = profile.ProfilePolicyRules
	}
	if opts.Confirm == nil {
		return nil, false, session.cancel(sgp22.CancelSessionReasonEndUserRejection, ErrRejected)
	}
	if err := opts.Confirm(ctx, slices.Clone(commands)); err != nil {
		return nil, false, session.cancel(downloadCancelReason(err), err)
	}
	if err := ctx.Err(); err != nil {
		return nil, false, session.cancel(downloadCancelReason(err), err)
	}
	cardReq := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(68), signed, reply.Signature3)
	// A preceding disable selects the newly vacated port for the enable.
	if opts.TargetPort != nil && rpmSelectsPort(commands) {
		mode, highest, _ := c.portConfiguration()
		if *opts.TargetPort > highest || mode != iso7816.MEPA1 && mode != iso7816.MEPB || mode == iso7816.MEPA1 && *opts.TargetPort == 0 {
			return nil, false, session.cancel(sgp22v3.CancelSessionReasonSessionAborted, iso7816.ErrPortUnavailable)
		}
		cardReq.Children = append(cardReq.Children, bertlv.NewValue(bertlv.Universal.Primitive(2), []byte{*opts.TargetPort}))
	}
	result, err := c.managementAPDU(cardReq)
	if err != nil {
		var status apdu.StatusError
		if errors.As(err, &status) {
			return nil, false, session.cancel(sgp22v3.CancelSessionReasonLoadRPMPackageError, err)
		}
		return nil, false, errors.Join(ErrStateUncertain, err)
	}
	out, n, executionErr := decodeRPMResult(result, reply.TransactionID, commands)
	if n == nil {
		return out, false, executionErr
	}
	if !strings.EqualFold(n.Notification.Address, address.Host) {
		return out, false, errors.New("RPM notification recipient mismatch")
	}
	if err = c.deliverNotifications(n); err != nil {
		return out, false, errors.Join(executionErr, ErrNotificationPending, err)
	}
	return out, len(pending) == 1, executionErr
}

func rpmSelectsPort(commands []RPMCommand) bool {
	for _, cmd := range commands {
		switch cmd.Action {
		case "disable":
			return false
		case "enable":
			return true
		}
	}
	return false
}

func (c *Client) managementAPDU(request *bertlv.TLV) (*bertlv.TLV, error) {
	raw, err := request.Bytes()
	if err != nil {
		return nil, err
	}
	data, err := c.APDU.TransmitRaw(raw)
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

func (c *Client) managementAuth(address string, allowed []byte, device DeviceInfo, kind byte, iccid sgp22.ICCID, eid, tac []byte) (*sgp22v3.ES9AuthenticateClientResponse, error) {
	u := &url.URL{Scheme: "https", Host: address}
	req, err := c.authenticationRequest(u, "", "", device, strings.ToUpper(hex.EncodeToString(allowed)))
	if err != nil {
		return nil, err
	}
	req.ContextKind = kind
	req.ICCID = iccid
	req.TargetEID = eid
	req.TargetTAC = tac
	return c.authenticate(u, req)
}
