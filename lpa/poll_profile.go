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
func (c Client) PollProfile(ctx context.Context, iccid sgp22.ICCID, opts RPMOptions) ([]RPMResult, error) {
	if err := c.requireV3(ctx); err != nil {
		return nil, err
	}
	profile, err := c.selectedProfile(iccid, sgp22v3.TagRPMConfiguration)
	if err != nil {
		return nil, err
	}
	config := profile.RPMConfiguration
	if config == nil || !validFQDN(config.PollingAddress) {
		return nil, errors.New("profile has no valid RPM polling address")
	}
	c.HTTP = c.HTTP.WithContext(ctx)
	allowedCI := strings.ToUpper(hex.EncodeToString(config.AllowedCI))
	events := []*sgp22v3.EventEntry{{Address: config.PollingAddress, EventType: 2}}
	visited := make(map[[3]string]bool)
	var results []RPMResult
	for len(events) > 0 {
		event := *events[0]
		events = events[1:]
		if event.EventType != 2 || !event.MatchesICCID(iccid) {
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
			resp, err := c.authenticateEvent(address, opts.Device, event, iccid, ci)
			if err != nil {
				return results, err
			}
			if resp.Kind == sgp22v3.AuthenticationEvents {
				events = append(resp.EventEntries, events...)
				break
			}
			outcome, pending, err := c.executeRPM(ctx, address, resp, opts)
			if outcome != nil {
				results = append(results, *outcome)
			}
			if err != nil {
				return results, err
			}
			if !pending {
				break
			}
			event = sgp22v3.EventEntry{Address: address.Host, EventType: 2}
			ci = resp.PendingRPMCI
		}
	}
	return results, nil
}
