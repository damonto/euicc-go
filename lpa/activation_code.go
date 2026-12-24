package lpa

import (
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
)

// ActivationCode holds the fields shared by manual and QR activation codes.
type ActivationCode struct {
	SMDP                     *url.URL
	MatchingID               string
	OID                      string
	ConfirmationCodeRequired bool
	CIIndicator              string
	DeleteNotificationForDC  []byte
}

var dnsLabel = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")
var matchingID = regexp.MustCompile("^[A-Z0-9-]*$")

func validFQDN(host string) bool {
	if host == "" || len(host) > 253 || net.ParseIP(host) != nil {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func validateServer(u *url.URL) error {
	if u == nil || u.Scheme != "https" || !validFQDN(u.Host) || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.ForceQuery {
		return errors.New("expected an HTTPS server address containing only a DNS hostname")
	}
	return nil
}

// MarshalText produces the QR payload. Manual entry omits the LPA: prefix.
func (ac ActivationCode) MarshalText() ([]byte, error) {
	if err := validateServer(ac.SMDP); err != nil {
		return nil, err
	}
	if !matchingID.MatchString(ac.MatchingID) {
		return nil, errors.New("invalid matching ID")
	}
	if ac.OID != "" {
		oid, err := x509.ParseOID(ac.OID)
		if err != nil || oid.String() != ac.OID {
			return nil, errors.New("invalid SM-DP+ OID")
		}
	}
	if ac.CIIndicator != "" {
		if _, err := parseIndicator(ac.CIIndicator); err != nil {
			return nil, err
		}
	}
	flag := ""
	if ac.ConfirmationCodeRequired {
		flag = "1"
	}
	notification := ""
	if ac.DeleteNotificationForDC != nil {
		var n bertlv.TLV
		if err := n.UnmarshalBinary(ac.DeleteNotificationForDC); err != nil || !n.Tag.Equal(bertlv.ContextSpecific.Constructed(99)) || len(n.Children) != 2 || !n.Children[0].Tag.Equal(bertlv.ContextSpecific.Constructed(47)) || !validSignature(n.Children[1]) {
			return nil, errors.New("invalid device change notification")
		}
		notification = strings.ToUpper(hex.EncodeToString(ac.DeleteNotificationForDC))
	}
	fields := []string{"1", ac.SMDP.Host, ac.MatchingID, ac.OID, flag, ac.CIIndicator, notification}
	for len(fields) > 3 && fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	code := strings.Join(fields, "$")
	if notification == "" && len(code) > 255 {
		return nil, errors.New("activation code exceeds 255 characters")
	}
	return []byte("LPA:" + code), nil
}

func (ac *ActivationCode) UnmarshalText(text []byte) error {
	code := strings.TrimPrefix(string(text), "LPA:")
	parts := strings.SplitN(code, "$", 8)
	if (len(parts) < 7 || parts[6] == "") && len(code) > 255 || len(parts) < 3 || parts[0] != "1" {
		return errors.New("invalid activation code format")
	}
	parsed := ActivationCode{SMDP: &url.URL{Scheme: "https", Host: parts[1]}, MatchingID: parts[2]}
	if len(parts) > 3 {
		parsed.OID = parts[3]
	}
	if len(parts) > 4 {
		if parts[4] != "1" && !(len(parts) >= 6 && parts[4] == "") {
			return fmt.Errorf("invalid confirmation flag %q", parts[4])
		}
		parsed.ConfirmationCodeRequired = parts[4] == "1"
	}
	if len(parts) > 5 {
		parsed.CIIndicator = parts[5]
	}
	if len(parts) > 6 && parts[6] != "" {
		var err error
		parsed.DeleteNotificationForDC, err = hex.DecodeString(parts[6])
		if err != nil {
			return err
		}
	}
	if _, err := parsed.MarshalText(); err != nil {
		return err
	}
	*ac = parsed
	return nil
}

func parseIndicator(indicator string) ([]byte, error) {
	raw := strings.ReplaceAll(indicator, "-", "")
	if len(raw) == 0 || len(raw) > 40 || strings.ToUpper(raw) != raw {
		return nil, errors.New("invalid CI public key indicator")
	}
	return hex.DecodeString(raw)
}
