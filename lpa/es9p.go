package lpa

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// InitiateAuthentication initiates the authentication process.
//
// See SGP.22 v3.1 §5.6.1, ES9p.InitiateAuthentication.
func (c *Client) InitiateAuthentication(address *url.URL) (*sgp22v3.ES9InitiateAuthenticationResponse, error) {
	return c.initiateAuthentication(address, "", "")
}

func (c *Client) initiateAuthentication(address *url.URL, oid, ciIndicator string) (*sgp22v3.ES9InitiateAuthenticationResponse, error) {
	if err := validateServer(address); err != nil {
		return nil, err
	}
	c.HTTP.Client.CloseIdleConnections()
	request := sgp22v3.ES9InitiateAuthenticationRequest{Address: address.Host}
	info, err := c.EUICCInfo1()
	if err != nil {
		return nil, err
	}
	request.Info1 = info.ResponseData
	request.LPARSPCapability = bertlv.NewValue(bertlv.ContextSpecific.Primitive(5), []byte{2, 0xc4}) // CRL stapling, certificate chains and signed SM-DS responses
	capabilities := info.RSPCapabilities
	// Pre-v3 cards report their RSP capabilities only in EUICCInfo2.
	legacyCard := capabilities == nil
	if legacyCard {
		if info.LowestSVN.Major != 2 || info.HighestSVN != nil || info.SigningKeyIDsV3 != nil {
			return nil, errors.New("inconsistent eUICC version and capabilities")
		}
		info2, err := c.EUICCInfo2()
		if err != nil {
			return nil, err
		}
		if info2.LowestSVN != info.LowestSVN || info2.RSPCapabilities.Has(sgp22v3.RSPCapabilitiesInInfo1) {
			return nil, errors.New("inconsistent EUICCInfo1 and EUICCInfo2")
		}
		capabilities = info2.RSPCapabilities
	}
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
		request.Info1, err = restricted.Bytes()
		if err != nil {
			return nil, err
		}
	}
	if request.Challenge, err = c.EUICCChallenge(); err != nil {
		return nil, err
	}
	r, err := sgp22.InvokeHTTP(c.HTTP, address, &request)
	if err != nil {
		return nil, err
	}
	r.LegacyCard = legacyCard
	r.CardCapabilities = capabilities
	if err := checkIdentity(r.CardRequest(), address.Host, oid); err != nil {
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
	r.LPARSPCapability = request.LPARSPCapability
	if len(prefix) > 0 {
		key, err := serverAuthorityKeyID(r.CardRequest())
		if err != nil {
			return nil, err
		}
		if !bytes.HasPrefix(key, prefix) || !slices.ContainsFunc(info.VerificationKeyIDs, func(k []byte) bool { return bytes.Equal(k, key) }) {
			return nil, errors.New("server certificate chain does not match allowed CI")
		}
	}
	challenge := r.Signed1.First(bertlv.ContextSpecific.Primitive(1))
	if !bytes.Equal(challenge.Value, request.Challenge) {
		return nil, errors.New("signed eUICC challenge mismatch")
	}
	return r, nil
}

// HandleNotification handles the pending notification.
//
// See SGP.22 v3.1 §5.6.4, ES9p.HandleNotification.
func (c *Client) HandleNotification(pendingNotification *sgp22v3.PendingNotification) error {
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

func (c *Client) deliverNotifications(result *sgp22v3.PendingNotification) error {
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
