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
func (c *Client) Discovery(ctx context.Context, address *url.URL, device DeviceInfo, eventID string) ([]sgp22.EventEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resp, err := c.authenticateEvent(ctx, address, device, sgp22.EventEntry{EventID: eventID}, nil, "")
	if err != nil {
		return nil, err
	}
	events, ok := resp.operation.(discoveryEvents)
	if !ok {
		reason := sgp22.CancelSessionReasonUndefined
		if c.version == V3 {
			reason = sgp22v3.CancelSessionReasonSessionAborted
		}
		return nil, resp.cancel(ctx, reason, errors.New("expected SM-DS event list"))
	}
	return events, nil
}

func (c *Client) authenticateEvent(ctx context.Context, address *url.URL, device DeviceInfo, event sgp22.EventEntry, iccid sgp22.ICCID, allowedCI string) (*authenticatedSession, error) {
	req, err := c.authenticationRequest(ctx, address, "", event.EventID, device, allowedCI)
	if err != nil {
		return nil, err
	}
	if c.version == V2 {
		return req.authenticateDiscoveryV2(ctx)
	}
	req.ICCID = iccid
	switch event.EventType {
	case sgp22.EventUnspecified:
		req.Operation = sgp22v3.OperationDownload | sgp22v3.OperationRPM
	case sgp22.EventDownload:
		req.Operation = sgp22v3.OperationDownload
	case sgp22.EventRPM:
		req.Operation = sgp22v3.OperationRPM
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
	return req.authenticate(ctx)
}

// ProcessEvent contacts a selected discovery event using the configured edition.
func (c *Client) ProcessEvent(ctx context.Context, event sgp22.EventEntry, opts *DownloadOptions) (*ProfileResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.version == V2 && (event.EventType != sgp22.EventUnspecified || event.SourceOID != "" || len(event.HashedICCIDs) != 0) {
		return nil, ErrV3Required
	}
	switch event.EventType {
	case sgp22.EventUnspecified, sgp22.EventDownload, sgp22.EventRPM:
	default:
		return nil, errors.New("unsupported SM-DS event type")
	}
	if opts == nil || event.EventID == "" {
		return nil, errors.New("event ID and download options required")
	}
	if err := opts.progress(ctx, DownloadStageAuthenticateClient); err != nil {
		return nil, err
	}
	address := event.URL()
	resp, err := c.authenticateEvent(ctx, address, opts.Device, event, nil, "")
	if err != nil {
		return nil, err
	}
	switch operation := resp.operation.(type) {
	case discoveryEvents:
		return &ProfileResult{Events: operation}, nil
	case downloadAuthorization:
		if event.EventType == sgp22.EventRPM {
			return nil, resp.cancel(ctx, sgp22v3.CancelSessionReasonSessionAborted, errors.New("RPM event returned a profile download"))
		}
		return resp.completeManagedDownload(ctx, opts, operation, false)
	case rpmAuthorization:
		if event.EventType == sgp22.EventDownload || opts.RPM == nil {
			return nil, resp.cancel(ctx, sgp22v3.CancelSessionReasonSessionAborted, errors.New("event requires RPM options"))
		}
		result, nextCI, err := resp.executeRPM(ctx, *opts.RPM)
		out := new(ProfileResult)
		if result != nil {
			out.RPM = append(out.RPM, *result)
		}
		if err != nil || nextCI == "" {
			return out, err
		}
		followups, err := c.RunRPM(ctx, &ActivationCode{SMDP: resp.address, CIIndicator: nextCI}, opts.Device, *opts.RPM)
		out.RPM = append(out.RPM, followups...)
		return out, err
	default:
		return nil, resp.cancel(ctx, sgp22v3.CancelSessionReasonSessionAborted, errors.New("unsupported event response"))
	}
}
