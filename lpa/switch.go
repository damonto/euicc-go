package lpa

import (
	"context"
	"errors"

	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// SwitchOptions identifies the eSIM ports involved in a local profile switch.
type SwitchOptions struct {
	Mode        iso7816.MEPMode
	CommandPort byte
	TargetPort  *byte
	Refresh     bool
}

func (c *Client) SwitchProfile(ctx context.Context, enable bool, identifier any, opts SwitchOptions) (*byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, err := profileIdentifierTLV(identifier)
	if err != nil {
		return nil, err
	}
	req := sgp22v3.ProfileOperationRequest{Identifier: id, Operation: sgp22.DisableProfile, Refresh: opts.Refresh}
	if enable {
		req.Operation = sgp22.EnableProfile
	}
	target := opts.TargetPort
	mode, highest, command := c.portConfiguration()
	if opts.Mode != mode || opts.CommandPort != command || target != nil && *target > highest {
		return nil, iso7816.ErrPortUnavailable
	}
	switch opts.Mode {
	case iso7816.SEP:
		if opts.CommandPort != 0 || target != nil {
			return nil, iso7816.ErrPortUnavailable
		}
	case iso7816.MEPA1:
		if opts.CommandPort != 0 || target != nil && *target == 0 || enable && target == nil {
			return nil, iso7816.ErrPortUnavailable
		}
		if enable {
			req.TargetPort = target
		}
	case iso7816.MEPA2:
		if opts.CommandPort != 0 || target != nil || opts.Refresh {
			return nil, errors.New("MEP-A2 requires card-assigned port and refreshFlag=false")
		}
	case iso7816.MEPB:
		if target != nil && *target != opts.CommandPort {
			return nil, iso7816.ErrPortUnavailable
		}
		target = &opts.CommandPort
	default:
		return nil, iso7816.ErrPortUnavailable
	}
	resp, err := invokeCardWrite(ctx, c.APDU, &req)
	if err != nil {
		return nil, err
	}
	if opts.Mode == iso7816.MEPA2 && enable {
		if resp.TargetPort == nil || *resp.TargetPort == 0 || *resp.TargetPort > highest {
			return nil, errors.Join(ErrStateUncertain, errors.New("invalid assigned port"))
		}
		return resp.TargetPort, nil
	}
	if resp.TargetPort != nil {
		return nil, errors.Join(ErrStateUncertain, errors.New("unexpected assigned port outside MEP-A2 enable"))
	}
	return target, nil
}

func (c *Client) portConfiguration() (iso7816.MEPMode, byte, byte) {
	if p, ok := c.APDU.(iso7816.PortProvider); ok {
		return p.PortConfiguration()
	}
	return iso7816.SEP, 0, 0
}
