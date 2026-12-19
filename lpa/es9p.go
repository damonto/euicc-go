package lpa

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	sgp22 "github.com/damonto/euicc-go/v2"
)

// InitiateAuthentication initiates the authentication process.
//
// See https://aka.pw/sgp22/v2.5#page=170 (Section 5.6.1, ES9p.InitiateAuthentication)
func (c *Client) InitiateAuthentication(address *url.URL) (*sgp22.ES9InitiateAuthenticationResponse, error) {
	return c.initiateAuthentication(address, "")
}

func (c *Client) initiateAuthentication(address *url.URL, oid string) (*sgp22.ES9InitiateAuthenticationResponse, error) {
	if err := validateServer(address); err != nil {
		return nil, err
	}
	c.HTTP.Client.CloseIdleConnections()
	var err error
	request := sgp22.ES9InitiateAuthenticationRequest{Address: address.Host}
	if request.Challenge, err = c.EUICCChallenge(); err != nil {
		return nil, err
	}
	info, err := c.EUICCInfo1()
	if err != nil {
		return nil, err
	}
	request.Info1 = info.ResponseData
	r, err := sgp22.InvokeHTTP(c.HTTP, address, &request)
	if err != nil {
		return nil, err
	}
	if err := checkIdentity(r.CardRequest(), address.Host, oid); err != nil {
		return nil, err
	}
	challenge := r.Signed1.First(bertlv.ContextSpecific.Primitive(1))
	if !bytes.Equal(challenge.Value, request.Challenge) {
		return nil, errors.New("signed eUICC challenge mismatch")
	}
	return r, nil
}

// HandleNotification handles the pending notification.
//
// See https://aka.pw/sgp22/v2.5#page=177 (Section 5.6.4, ES9p.HandleNotification)
func (c *Client) HandleNotification(pendingNotification *sgp22.PendingNotification) error {
	if pendingNotification == nil || pendingNotification.Notification == nil || pendingNotification.PendingNotification == nil || !validFQDN(pendingNotification.Notification.Address) {
		return errors.New("invalid pending notification")
	}
	request := sgp22.ES9HandleNotificationRequest{
		PendingNotification: pendingNotification.PendingNotification,
	}
	_, err := sgp22.InvokeHTTP(c.HTTP, &url.URL{
		Scheme: "https",
		Host:   pendingNotification.Notification.Address,
	}, &request)
	return err
}

// SendNotifications drains the pending queue in recipient and sequence order.
// A failed send or removal leaves later records for that recipient for retry.
func (c *Client) SendNotifications() error {
	return c.deliverNotifications(nil)
}

func (c *Client) deliverNotifications(result *sgp22.PendingNotification) error {
	items, err := c.RetrieveNotificationList(nil)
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
		host := strings.ToLower(item.Notification.Address)
		if blocked != "" && host == blocked {
			continue
		}
		err := c.HandleNotification(item)
		if err == nil {
			err = c.RemoveNotificationFromList(item.Notification.SequenceNumber)
		}
		if err != nil {
			blocked = host
			failures = append(failures, fmt.Errorf("deliver notification %d for %s: %w", item.Notification.SequenceNumber, host, err))
		}
	}
	return errors.Join(failures...)
}
