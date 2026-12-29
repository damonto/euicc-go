package lpa

import (
	"context"
	"crypto/x509"
	"errors"
	"net/url"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// Discovery queries one SM-DS. Use an empty event ID for the root SM-DS.
func (c Client) Discovery(ctx context.Context, address *url.URL, device DeviceInfo, eventID string) ([]*sgp22v3.EventEntry, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	resp, err := c.authenticateEvent(address, device, sgp22v3.EventEntry{EventID: eventID}, nil, "")
	if err != nil {
		return nil, err
	}
	if resp.Kind != sgp22v3.AuthenticationEvents {
		return nil, c.session(address, resp).cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("expected SM-DS event list"))
	}
	return resp.EventEntries, nil
}

func (c *Client) authenticateEvent(address *url.URL, device DeviceInfo, event sgp22v3.EventEntry, iccid sgp22.ICCID, allowedCI string) (*sgp22v3.ES9AuthenticateClientResponse, error) {
	req, err := c.authenticationRequest(address, "", event.EventID, device, allowedCI)
	if err != nil {
		return nil, err
	}
	req.ICCID = iccid
	req.Operation = 3
	if event.EventType == 1 || event.EventType == 2 {
		req.Operation = byte(event.EventType)
	}
	req.MatchingIDSource = bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), nil)
	if event.SourceOID != "" {
		oid, err := x509.ParseOID(event.SourceOID)
		if err != nil {
			return nil, err
		}
		raw, err := oid.MarshalBinary()
		if err != nil {
			return nil, err
		}
		req.MatchingIDSource = bertlv.NewValue(bertlv.ContextSpecific.Primitive(2), raw)
	}
	return c.authenticate(address, req)
}

// ProcessEvent contacts one selected discovery event. An SM-DS returns further
// entries for the caller to select. An SM-DP+ returns the installation outcome.
func (c Client) ProcessEvent(ctx context.Context, event sgp22v3.EventEntry, opts *DownloadOptions) ([]*sgp22v3.EventEntry, *sgp22v3.LoadBoundProfilePackageResponse, error) {
	result, err := c.processManagementEvent(ctx, event, opts, nil)
	if result == nil {
		return nil, nil, err
	}
	return result.Events, result.Installation, err
}

// ManagementEventResult is the outcome from the authenticated event recipient.
// A signed installation or RPM result may be returned with a notification error.
type ManagementEventResult struct {
	Events       []*sgp22v3.EventEntry
	Installation *sgp22v3.LoadBoundProfilePackageResponse
	RPM          []RPMResult
}

// ProcessManagementEvent accepts signed events for either download or RPM,
// including an intermediate event from a cascaded SM-DS.
func (c Client) ProcessManagementEvent(ctx context.Context, event sgp22v3.EventEntry, opts *DownloadOptions, rpm RPMOptions) (*ManagementEventResult, error) {
	return c.processManagementEvent(ctx, event, opts, &rpm)
}

func (c Client) processManagementEvent(ctx context.Context, event sgp22v3.EventEntry, opts *DownloadOptions, rpm *RPMOptions) (*ManagementEventResult, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	if opts == nil || event.EventID == "" {
		return nil, errors.New("event ID and download options required")
	}
	if err := opts.progress(ctx, DownloadStageAuthenticateClient); err != nil {
		return nil, err
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	address := event.URL()
	resp, err := c.authenticateEvent(address, opts.Device, event, nil, "")
	if err != nil {
		return nil, err
	}
	session := c.session(address, resp)
	switch resp.Kind {
	case sgp22v3.AuthenticationEvents:
		return &ManagementEventResult{Events: resp.EventEntries}, nil
	case sgp22v3.AuthenticationDownload:
		if event.EventType == 2 {
			return nil, session.cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("RPM event returned a profile download"))
		}
		return c.completeManagedDownload(ctx, address, opts, resp, false, rpm)
	case sgp22v3.AuthenticationRPM:
		if event.EventType == 1 || rpm == nil {
			return nil, session.cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("event requires RPM options"))
		}
		rpmOpts := *rpm
		rpmOpts.Device = opts.Device
		result, pending, err := c.executeRPM(ctx, address, resp, rpmOpts)
		out := new(ManagementEventResult)
		if result != nil {
			out.RPM = append(out.RPM, *result)
		}
		if err != nil || !pending {
			return out, err
		}
		followups, err := c.RunRPM(ctx, &ActivationCode{SMDP: address, CIIndicator: resp.PendingRPMCI}, rpmOpts)
		out.RPM = append(out.RPM, followups...)
		return out, err
	default:
		return nil, session.cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("unsupported event response"))
	}
}

// ErrFollowupRPM indicates the profile was installed and its receipt delivered
// before the pending RPM session failed.
var ErrFollowupRPM = errors.New("post-installation RPM failed")

func (c Client) completeManagedDownload(ctx context.Context, address *url.URL, opts *DownloadOptions, resp *sgp22v3.ES9AuthenticateClientResponse, codeRequired bool, rpm *RPMOptions) (*ManagementEventResult, error) {
	receipt, err := c.completeDownload(ctx, address, opts, resp, codeRequired)
	result := &ManagementEventResult{Installation: receipt}
	if err != nil || !receipt.RPMPending || rpm == nil {
		return result, err
	}
	rpmOpts := *rpm
	rpmOpts.Device = opts.Device
	result.RPM, err = c.RunRPM(ctx, &ActivationCode{SMDP: address, CIIndicator: resp.PendingRPMCI}, rpmOpts)
	if err != nil {
		return result, errors.Join(ErrFollowupRPM, err)
	}
	return result, nil
}
