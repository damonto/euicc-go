package lpa

import (
	"bytes"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	sgp22 "github.com/damonto/euicc-go/v2"
)

func checkIdentity(r *sgp22.AuthenticateServerRequest, host, oid string) error {
	address := r.Signed1.First(bertlv.ContextSpecific.Primitive(3))
	id := r.Signed1.First(bertlv.ContextSpecific.Primitive(0))
	if !hasTag(r.Signed1, bertlv.Universal.Constructed(16)) || id == nil || len(id.Value) == 0 || len(id.Value) > 16 || !bytes.Equal(id.Value, r.TransactionID) {
		return errors.New("authentication transaction ID mismatch")
	}
	if address == nil || !validFQDN(string(address.Value)) || !strings.EqualFold(string(address.Value), host) {
		return errors.New("signed server address mismatch")
	}
	for _, tag := range []uint64{1, 4} {
		challenges := r.Signed1.Find(bertlv.ContextSpecific.Primitive(tag))
		if len(challenges) != 1 || len(challenges[0].Value) != 16 {
			return errors.New("expected two 16-byte authentication challenges")
		}
	}
	if len(r.Signed1.Find(bertlv.ContextSpecific.Primitive(0))) != 1 || len(r.Signed1.Find(bertlv.ContextSpecific.Primitive(3))) != 1 {
		return errors.New("ambiguous signed server identity")
	}
	if !validSignature(r.Signature1) || !hasTag(r.Certificate, bertlv.Universal.Constructed(16)) ||
		!hasTag(r.UsedIssuer, bertlv.Universal.Primitive(4)) || len(r.UsedIssuer.Value) == 0 {
		return errors.New("incomplete authentication response")
	}
	if oid == "" {
		return nil
	}
	return verifyCertificateOID(r.Certificate, oid)
}

func verifyCertificateOID(certificate *bertlv.TLV, oid string) error {
	// The card verifies the certificate. Read its extensions without requiring
	// the host crypto provider to implement the card's authentication curve.
	extensions := certificate.Select(bertlv.Universal.Constructed(16), bertlv.ContextSpecific.Constructed(3), bertlv.Universal.Constructed(16))
	if extensions == nil {
		return errors.New("authentication certificate lacks extensions")
	}
	for _, item := range extensions.Children {
		der, err := item.Bytes()
		if err != nil {
			return err
		}
		var ext pkix.Extension
		rest, err := asn1.Unmarshal(der, &ext)
		if err != nil || len(rest) != 0 {
			return errors.New("invalid certificate extension")
		}
		if !ext.Id.Equal(asn1.ObjectIdentifier{2, 5, 29, 17}) {
			continue
		}
		var names []asn1.RawValue
		rest, err = asn1.Unmarshal(ext.Value, &names)
		if err != nil || len(rest) != 0 {
			return errors.New("invalid subjectAltName")
		}
		for _, name := range names {
			if name.Class != asn1.ClassContextSpecific || name.Tag != 8 || name.IsCompound {
				continue
			}
			var registered x509.OID
			if err := registered.UnmarshalBinary(name.Bytes); err != nil {
				return err
			}
			if registered.String() == oid {
				return nil
			}
		}
	}
	return errors.New("activation code OID does not match authentication certificate")
}

func validSignature(t *bertlv.TLV) bool {
	return hasTag(t, bertlv.Application.Primitive(55)) && len(t.Value) == 64
}

func hasTag(t *bertlv.TLV, tag bertlv.Tag) bool { return t != nil && t.Tag.Equal(tag) }
