package driver

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/damonto/euicc-go/bertlv"
)

var (
	oidKeyUsage                 = asn1.ObjectIdentifier{2, 5, 29, 15}
	oidExtendedKeyUsage         = asn1.ObjectIdentifier{2, 5, 29, 37}
	oidIssuingDistributionPoint = asn1.ObjectIdentifier{2, 5, 29, 28}
	oidAuthorityKeyIdentifier   = asn1.ObjectIdentifier{2, 5, 29, 35}
	oidCRLNumber                = asn1.ObjectIdentifier{2, 5, 29, 20}
	oidGSMAExpirationDate       = asn1.ObjectIdentifier{2, 23, 146, 1, 2, 0, 1}
	partialCRLExtensions        = []asn1.ObjectIdentifier{{2, 5, 29, 27}, {2, 23, 146, 1, 2, 0, 2}, {2, 23, 146, 1, 2, 0, 3}}
)

// Cache only verified full CRLs, scoped to their signing issuer and distribution point.
type revocationChecker struct {
	esimRoots *x509.CertPool
	client    *http.Client
	mu        sync.Mutex
	lists     map[string]*x509.RevocationList
}

func newRevocationChecker() *revocationChecker {
	return &revocationChecker{client: &http.Client{Timeout: 10 * time.Second}, lists: make(map[string]*x509.RevocationList)}
}

func (c *revocationChecker) verify(state tls.ConnectionState) error {
	var failures []error
	for _, chain := range state.VerifiedChains {
		if err := c.verifyChain(chain); err == nil {
			return nil
		} else {
			failures = append(failures, err)
		}
	}
	if len(failures) == 0 {
		return errors.New("no verified RSP certificate chain")
	}
	return errors.Join(failures...)
}

func (c *revocationChecker) verifyChain(chain []*x509.Certificate) error {
	if len(chain) < 2 {
		return errors.New("expected an issued RSP server certificate")
	}
	esim := true
	if c.esimRoots != nil {
		_, err := chain[len(chain)-1].Verify(x509.VerifyOptions{Roots: c.esimRoots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
		esim = err == nil
	}
	for i, cert := range chain[:len(chain)-1] {
		issuer := chain[i+1]
		if esim && (len(cert.SubjectKeyId) == 0 || len(issuer.SubjectKeyId) == 0 || !bytes.Equal(cert.AuthorityKeyId, issuer.SubjectKeyId)) {
			return errors.New("RSP certificate key identifiers do not match")
		}
		if esim && i == 0 && (!criticalExtension(cert, oidKeyUsage) || !criticalExtension(cert, oidExtendedKeyUsage)) {
			return errors.New("missing critical TLS key usage extensions")
		}
		list, err := c.currentList(cert, issuer)
		if err != nil {
			return err
		}
		for _, entry := range list.RevokedCertificateEntries {
			if entry.SerialNumber.Cmp(cert.SerialNumber) == 0 || (i+2 == len(chain) && entry.SerialNumber.Cmp(issuer.SerialNumber) == 0) {
				return errors.New("revoked RSP certificate")
			}
		}
	}
	return nil
}

func (c *revocationChecker) currentList(cert, issuer *x509.Certificate) (*x509.RevocationList, error) {
	if len(cert.CRLDistributionPoints) == 0 {
		return nil, errors.New("missing CRL distribution point")
	}
	var failures []error
	for _, url := range cert.CRLDistributionPoints {
		key := string(issuer.Raw) + url
		c.mu.Lock()
		list := c.lists[key]
		c.mu.Unlock()
		now := time.Now()
		if list != nil && !now.Before(list.ThisUpdate) && now.Before(list.NextUpdate) {
			return list, nil
		}
		list, err := c.fetch(url, issuer)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		c.mu.Lock()
		// Concurrent handshakes may finish out of order. Keep the newer CRL.
		if current := c.lists[key]; current != nil && current.Number.Cmp(list.Number) > 0 {
			list = current
		} else {
			c.lists[key] = list
		}
		c.mu.Unlock()
		if time.Now().Before(list.ThisUpdate) || !time.Now().Before(list.NextUpdate) {
			return nil, errors.New("cached CRL is outside its validity period")
		}
		return list, nil
	}
	return nil, fmt.Errorf("verify certificate revocation: %w", errors.Join(failures...))
}

func (c *revocationChecker) fetch(url string, issuer *x509.Certificate) (*x509.RevocationList, error) {
	resp, err := c.client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CRL HTTP status %d", resp.StatusCode)
	}
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("CRL exceeds size limit")
	}
	list, err := x509.ParseRevocationList(data)
	if err != nil {
		der, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(data)))
		if err != nil {
			return nil, err
		}
		list, err = x509.ParseRevocationList(der)
		if err != nil {
			return nil, err
		}
	}
	if list.Number == nil || list.Number.Sign() < 0 {
		return nil, errors.New("missing or invalid CRL number")
	}
	if err := list.CheckSignatureFrom(issuer); err != nil {
		return nil, err
	}
	if !bytes.Equal(list.RawIssuer, issuer.RawSubject) || !bytes.Equal(list.AuthorityKeyId, issuer.SubjectKeyId) {
		return nil, errors.New("CRL issuer mismatch")
	}
	now := time.Now()
	if now.Before(list.ThisUpdate) || !now.Before(list.NextUpdate) {
		return nil, errors.New("CRL is outside its validity period")
	}
	if err := validateCRLScope(list, url); err != nil {
		return nil, err
	}
	return list, nil
}

func criticalExtension(cert *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	for _, ext := range cert.Extensions {
		if ext.Id.Equal(oid) {
			return ext.Critical
		}
	}
	return false
}

func validateCRLScope(list *x509.RevocationList, url string) error {
	for _, ext := range list.Extensions {
		switch {
		case slices.ContainsFunc(partialCRLExtensions, ext.Id.Equal):
			return errors.New("delta or segmented CRL cannot establish certificate status")
		case ext.Id.Equal(oidIssuingDistributionPoint):
			if !fullDistributionPoint(ext.Value, url) {
				return errors.New("CRL distribution point does not cover this certificate")
			}
		case ext.Id.Equal(oidAuthorityKeyIdentifier), ext.Id.Equal(oidCRLNumber):
			// Authority key identifier and CRL number are parsed by crypto/x509.
		default:
			if ext.Critical {
				return fmt.Errorf("unsupported critical CRL extension %s", ext.Id)
			}
		}
	}
	for _, entry := range list.RevokedCertificateEntries {
		for _, ext := range entry.Extensions {
			if !ext.Critical {
				continue
			}
			if !ext.Id.Equal(oidGSMAExpirationDate) {
				return fmt.Errorf("unsupported critical CRL entry extension %s", ext.Id)
			}
			// Check the GSMA expiration date. Retain the revocation even after expiry.
			var expiry time.Time
			rest, err := asn1.Unmarshal(ext.Value, &expiry)
			if err != nil || len(rest) != 0 {
				return errors.New("invalid CRL entry expiration date")
			}
		}
	}
	return nil
}

// SGP.22 permits a fullName plus optional false scope flags. Scoped or
// indirect CRLs cannot establish the status of every certificate in the chain.
func fullDistributionPoint(der []byte, url string) bool {
	var seq bertlv.TLV
	if seq.UnmarshalBinary(der) != nil || !seq.Tag.Equal(bertlv.Universal.Constructed(16)) {
		return false
	}
	matched := false
	for _, field := range seq.Children {
		if field.Tag.Equal(bertlv.ContextSpecific.Constructed(0)) {
			names := field.First(bertlv.ContextSpecific.Constructed(0))
			if names == nil || len(field.Children) != 1 {
				return false
			}
			for _, name := range names.Children {
				if name.Tag.Equal(bertlv.ContextSpecific.Primitive(6)) && string(name.Value) == url {
					matched = true
				}
			}
			continue
		}
		switch field.Tag.Value() {
		case 1, 2, 4, 5:
			if !field.Tag.Equal(bertlv.ContextSpecific.Primitive(field.Tag.Value())) || !bytes.Equal(field.Value, []byte{0}) {
				return false
			}
		default:
			return false
		}
	}
	return matched
}
