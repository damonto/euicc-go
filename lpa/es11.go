package lpa

import (
	"context"
	"errors"
	"net/url"

	sgp22 "github.com/damonto/euicc-go/v2"
)

// Discovery queries one SM-DS. Use an empty event ID for the root SM-DS.
func (c Client) Discovery(ctx context.Context, address *url.URL, device DeviceInfo, eventID string) ([]*sgp22.EventEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	resp, err := c.contactEvent(address, device, eventID)
	if err != nil {
		return nil, err
	}
	if resp.EventEntries == nil {
		return nil, errors.New("expected SM-DS events, received download metadata")
	}
	return resp.EventEntries, nil
}

func (c *Client) contactEvent(address *url.URL, device DeviceInfo, eventID string) (*sgp22.ES9AuthenticateClientResponse, error) {
	req, err := c.authenticationRequest(address, "", eventID, device)
	if err != nil {
		return nil, err
	}
	return c.authenticate(address, req)
}

// ProcessEvent contacts one selected discovery event. An SM-DS returns further
// entries for the caller to select. An SM-DP+ returns the installation outcome.
func (c Client) ProcessEvent(ctx context.Context, event sgp22.EventEntry, opts *DownloadOptions) ([]*sgp22.EventEntry, *sgp22.LoadBoundProfilePackageResponse, error) {
	if opts == nil || event.EventID == "" {
		return nil, nil, errors.New("event ID and download options required")
	}
	if err := opts.progress(ctx, DownloadStageAuthenticateClient); err != nil {
		return nil, nil, err
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	address := event.URL()
	resp, err := c.contactEvent(address, opts.Device, event.EventID)
	if err != nil {
		return nil, nil, err
	}
	if resp.EventEntries != nil {
		return resp.EventEntries, nil, nil
	}
	result, err := c.completeDownload(ctx, address, opts, resp, false)
	return nil, result, err
}
