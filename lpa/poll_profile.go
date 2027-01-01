package lpa

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// PollProfile retrieves signed RPM orders from the polling address stored for
// the selected profile. A signed SM-DS event carries its issuer into the next
// authentication. Every session includes the selected ICCID.
func (c *Client) PollProfile(ctx context.Context, iccid sgp22.ICCID, device DeviceInfo, opts RPMOptions) ([]RPMResult, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	profile, err := c.selectedProfile(ctx, iccid, sgp22v3.TagRPMConfiguration)
	if err != nil {
		return nil, err
	}
	config := profile.V3.RPMConfiguration
	if config == nil || !validFQDN(config.PollingAddress) {
		return nil, errors.New("profile has no valid RPM polling address")
	}
	allowedCI := strings.ToUpper(hex.EncodeToString(config.AllowedCI))
	events := []sgp22.EventEntry{{Address: config.PollingAddress, EventType: sgp22.EventRPM}}
	visited := make(map[[3]string]bool)
	var results []RPMResult
	for len(events) > 0 {
		event := events[0]
		events = events[1:]
		if event.EventType != sgp22.EventRPM || !event.MatchesICCID(iccid) {
			continue
		}
		key := [3]string{strings.ToLower(event.Address), event.SourceOID, event.EventID}
		if visited[key] {
			continue
		}
		visited[key] = true
		address := event.URL()
		ci := allowedCI
		for {
			if err := ctx.Err(); err != nil {
				return results, err
			}
			resp, err := c.authenticateEvent(ctx, address, device, event, iccid, ci)
			if err != nil {
				return results, err
			}
			if found, ok := resp.operation.(discoveryEvents); ok {
				events = append(found, events...)
				break
			}
			outcome, nextCI, err := resp.executeRPM(ctx, opts)
			if outcome != nil {
				results = append(results, *outcome)
			}
			if err != nil {
				return results, err
			}
			if nextCI == "" {
				break
			}
			event = sgp22.EventEntry{Address: address.Host, EventType: sgp22.EventRPM}
			ci = nextCI
		}
	}
	return results, nil
}
