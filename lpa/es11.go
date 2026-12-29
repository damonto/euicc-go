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
func (c Client) Discovery(ctx context.Context, address *url.URL, device DeviceInfo, eventID string) ([]*sgp22.EventEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	resp, err := c.authenticateEvent(address, device, sgp22.EventEntry{EventID: eventID}, nil, "")
	if err != nil {
		return nil, err
	}
	events, ok := resp.operation.(discoveryEvents)
	if !ok {
		reason := sgp22.CancelSessionReasonUndefined
		if c.version == V3 {
			reason = sgp22v3.CancelSessionReasonSessionAborted
		}
		return nil, resp.cancel(reason, errors.New("expected SM-DS event list"))
	}
	return events, nil
}

func (c *Client) authenticateEvent(address *url.URL, device DeviceInfo, event sgp22.EventEntry, iccid sgp22.ICCID, allowedCI string) (*authenticatedSession, error) {
	req, err := c.authenticationRequest(address, "", event.EventID, device, allowedCI)
	if err != nil {
		return nil, err
	}
	if c.version == V2 {
		return req.authenticateDiscoveryV2()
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
	return req.authenticate()
}

// ProcessEvent contacts one selected discovery event. An SM-DS returns further
// entries for the caller to select. An SM-DP+ returns the installation outcome.
func (c Client) ProcessEvent(ctx context.Context, event sgp22.EventEntry, opts *DownloadOptions) ([]*sgp22.EventEntry, *sgp22.LoadBoundProfilePackageResponse, error) {
	result, err := c.processEvent(ctx, event, opts, nil)
	if result == nil {
		return nil, nil, err
	}
	return result.Events, result.Installation, err
}

// ManagementEventResult is the outcome from the authenticated event recipient.
// A signed installation or RPM result may be returned with a notification error.
type ManagementEventResult struct {
	Events       []*sgp22.EventEntry
	Installation *sgp22.LoadBoundProfilePackageResponse
	RPM          []RPMResult
}

// ProcessManagementEvent accepts signed events for either download or RPM,
// including an intermediate event from a cascaded SM-DS.
func (c Client) ProcessManagementEvent(ctx context.Context, event sgp22.EventEntry, opts *DownloadOptions, rpm RPMOptions) (*ManagementEventResult, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	return c.processEvent(ctx, event, opts, &rpm)
}

func (c Client) processEvent(ctx context.Context, event sgp22.EventEntry, opts *DownloadOptions, rpm *RPMOptions) (*ManagementEventResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.version == V2 && (event.EventType != 0 || event.SourceOID != "" || len(event.HashedICCIDs) != 0) {
		return nil, ErrV3Required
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
	switch operation := resp.operation.(type) {
	case discoveryEvents:
		return &ManagementEventResult{Events: operation}, nil
	case downloadAuthorization:
		if event.EventType == 2 {
			return nil, resp.cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("RPM event returned a profile download"))
		}
		return resp.completeManagedDownload(ctx, opts, operation, false, rpm)
	case rpmAuthorization:
		if event.EventType == 1 || rpm == nil {
			return nil, resp.cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("event requires RPM options"))
		}
		rpmOpts := *rpm
		rpmOpts.Device = opts.Device
		result, nextCI, err := resp.executeRPM(ctx, rpmOpts)
		out := new(ManagementEventResult)
		if result != nil {
			out.RPM = append(out.RPM, *result)
		}
		if err != nil || nextCI == "" {
			return out, err
		}
		followups, err := c.RunRPM(ctx, &ActivationCode{SMDP: resp.address, CIIndicator: nextCI}, rpmOpts)
		out.RPM = append(out.RPM, followups...)
		return out, err
	default:
		return nil, resp.cancel(sgp22v3.CancelSessionReasonSessionAborted, errors.New("unsupported event response"))
	}
}
