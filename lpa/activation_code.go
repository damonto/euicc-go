package lpa

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// ActivationCode holds the fields shared by manual and QR activation codes.
type ActivationCode struct {
	SMDP                     *url.URL
	MatchingID               string
	OID                      string
	ConfirmationCodeRequired bool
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
	fields := []string{"1", ac.SMDP.Host, ac.MatchingID}
	if ac.OID != "" || ac.ConfirmationCodeRequired {
		fields = append(fields, ac.OID)
	}
	if ac.ConfirmationCodeRequired {
		fields = append(fields, "1")
	}
	code := strings.Join(fields, "$")
	if len(code) > 255 {
		return nil, errors.New("activation code exceeds 255 characters")
	}
	return []byte("LPA:" + code), nil
}

func (ac *ActivationCode) UnmarshalText(text []byte) error {
	code := strings.TrimPrefix(string(text), "LPA:")
	parts := strings.SplitN(code, "$", 6)
	if len(code) > 255 || len(parts) < 3 || parts[0] != "1" {
		return errors.New("invalid activation code format")
	}
	parsed := ActivationCode{SMDP: &url.URL{Scheme: "https", Host: parts[1]}, MatchingID: parts[2]}
	if len(parts) > 3 {
		parsed.OID = parts[3]
	}
	if len(parts) > 4 {
		if parts[4] != "1" && !(len(parts) == 6 && parts[4] == "") {
			return fmt.Errorf("invalid confirmation flag %q", parts[4])
		}
		parsed.ConfirmationCodeRequired = parts[4] == "1"
	}
	if _, err := parsed.MarshalText(); err != nil {
		return err
	}
	*ac = parsed
	return nil
}
