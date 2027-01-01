package lpa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

func (c *Client) initiateAuthentication(ctx context.Context, address *url.URL, oid, ciIndicator string) (*serverAuthentication, error) {
	if err := validateServer(address); err != nil {
		return nil, err
	}
	recipient := *address
	c.HTTP.Client.CloseIdleConnections()
	info, err := c.EUICCInfo1(ctx)
	if err != nil {
		return nil, err
	}
	capabilities, err := c.cardCapabilities(ctx, info)
	if err != nil {
		return nil, err
	}
	info1 := info.ResponseData
	var prefix []byte
	if ciIndicator != "" {
		prefix, err = parseIndicator(ciIndicator)
		if err != nil {
			return nil, err
		}
		var restricted bertlv.TLV
		if err := restricted.UnmarshalBinary(info.ResponseData); err != nil {
			return nil, err
		}
		keys := restricted.First(bertlv.ContextSpecific.Constructed(9))
		keys.Children = slices.DeleteFunc(keys.Children, func(k *bertlv.TLV) bool { return !bytes.HasPrefix(k.Value, prefix) })
		if len(keys.Children) == 0 {
			return nil, errors.New("no verification CI matches the supplied indicator")
		}
		info1, err = restricted.Bytes()
		if err != nil {
			return nil, err
		}
	}
	challenge, err := c.EUICCChallenge(ctx)
	if err != nil {
		return nil, err
	}
	request := &sgp22.InitiateAuthenticationRequest{
		Address: recipient.Host, Challenge: challenge, Info1: info1,
	}
	if c.version == V3 {
		// CRL stapling, certificate chains and signed SM-DS responses.
		request.LPARSPCapability = bertlv.NewValue(bertlv.ContextSpecific.Primitive(5), []byte{2, 0xc4})
	}
	r, err := sgp22.InvokeHTTP(ctx, c.HTTP, &recipient, request)
	if err != nil {
		return nil, err
	}
	if info.RSPCapabilities == nil && r.Signed1.First(bertlv.ContextSpecific.Constructed(5)) != nil {
		return nil, errors.New("unexpected signed v3 context without RSP capabilities in EUICCInfo1")
	}
	card := &serverAuthentication{
		InitiateAuthenticationResponse: r,
		session:                        rspSession{client: c, address: &recipient, id: r.TransactionID, cardCaps: capabilities},
		LPARSPCapability:               request.LPARSPCapability,
	}
	card.session.serverCaps, err = c.checkIdentity(card, recipient.Host, oid)
	if err != nil {
		return nil, err
	}
	keys := info.SigningKeyIDs
	selected := r.UsedIssuer
	if v3 := r.Signed1.Select(bertlv.ContextSpecific.Constructed(5), bertlv.ContextSpecific.Primitive(2)); v3 != nil {
		keys, selected = info.SigningKeyIDsV3, v3
	}
	if selected == nil || !slices.ContainsFunc(keys, func(key []byte) bool { return bytes.Equal(key, selected.Value) }) {
		return nil, errors.New("server selected an unadvertised signing CI")
	}
	if len(prefix) > 0 {
		key, err := serverAuthorityKeyID(card)
		if err != nil {
			return nil, err
		}
		if !bytes.HasPrefix(key, prefix) || !slices.ContainsFunc(info.VerificationKeyIDs, func(k []byte) bool { return bytes.Equal(k, key) }) {
			return nil, errors.New("server certificate chain does not match allowed CI")
		}
	}
	if !bytes.Equal(r.Signed1.First(bertlv.ContextSpecific.Primitive(1)).Value, challenge) {
		return nil, errors.New("signed eUICC challenge mismatch")
	}
	return card, nil
}

// HandleNotification handles the pending notification.
//
// See SGP.22 v3.1 §5.6.4, ES9p.HandleNotification.
func (c *Client) HandleNotification(ctx context.Context, pendingNotification *sgp22.PendingNotification) error {
	if pendingNotification == nil || pendingNotification.Notification == nil || pendingNotification.PendingNotification == nil || !validFQDN(pendingNotification.Notification.Address) {
		return errors.New("invalid pending notification")
	}
	request := sgp22.ES9HandleNotificationRequest{
		PendingNotification: pendingNotification.PendingNotification,
	}
	_, err := sgp22.InvokeHTTP(ctx, c.HTTP, &url.URL{
		Scheme: "https",
		Host:   pendingNotification.Notification.Address,
	}, &request)
	return err
}

// SendNotifications drains the pending queue in recipient and sequence order.
// A failed send or removal leaves later records for that recipient for retry.
func (c *Client) SendNotifications(ctx context.Context) error {
	return c.deliverNotifications(ctx, nil)
}

func (c *Client) deliverNotifications(ctx context.Context, result *sgp22.PendingNotification) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	items, err := c.RetrieveNotificationList(ctx, nil)
	if err != nil {
		return err
	}
	if result != nil {
		// Deliver earlier records for this recipient before the signed result.
		// The caller can drain the rest of the queue with SendNotifications.
		pending := items[:0]
		for _, n := range items {
			if strings.EqualFold(n.Notification.Address, result.Notification.Address) && n.Notification.SequenceNumber < result.Notification.SequenceNumber {
				pending = append(pending, n)
			}
		}
		items = append(pending, result)
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].Notification, items[j].Notification
		x, y := strings.ToLower(a.Address), strings.ToLower(b.Address)
		if x != y {
			return x < y
		}
		return a.SequenceNumber < b.SequenceNumber
	})
	var failures []error
	var blocked string
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}
		host := strings.ToLower(item.Notification.Address)
		if blocked != "" && host == blocked {
			continue
		}
		err := c.HandleNotification(ctx, item)
		if err == nil {
			cleanup, cancel := cleanupContext(ctx)
			err = c.RemoveNotificationFromList(cleanup, item.Notification.SequenceNumber)
			cancel()
		}
		if err != nil {
			blocked = host
			failures = append(failures, fmt.Errorf("deliver notification %d for %s: %w", item.Notification.SequenceNumber, host, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(failures...)
}
