package lpa

import (
	"bytes"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	wire "github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func checkIdentity(r *sgp22v3.AuthenticateServerRequest, host, oid string) error {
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
	if !validSignature(r.Signature1) || !hasTag(r.Certificate, bertlv.Universal.Constructed(16)) {
		return errors.New("incomplete authentication response")
	}
	if r.UsedIssuer != nil && !hasTag(r.UsedIssuer, bertlv.Universal.Primitive(4)) {
		return errors.New("invalid CI key identifier")
	}
	oldCI := r.UsedIssuer != nil && len(r.UsedIssuer.Value) > 0
	session := r.Signed1.First(bertlv.ContextSpecific.Constructed(5))
	capability := r.Signed1.First(bertlv.ContextSpecific.Primitive(6))
	if r.Signed1.First(bertlv.ContextSpecific.Primitive(5)) != nil || r.Signed1.First(bertlv.ContextSpecific.Constructed(6)) != nil {
		return errors.New("invalid server context encoding")
	}
	if session == nil && capability == nil {
		if r.CRLList != nil || r.OtherCertsInChain != nil {
			return errors.New("unexpected v3 certificate data without signed server context")
		}
	} else {
		if r.LegacyCard {
			return errors.New("unexpected v3 server context for a legacy card")
		}
		contexts := r.Signed1.Find(bertlv.ContextSpecific.Constructed(5))
		var serverCaps sgp22.CapabilityBits
		if len(contexts) != 1 || len(r.Signed1.Find(bertlv.ContextSpecific.Primitive(6))) != 1 || capability.UnmarshalValue(&serverCaps) != nil {
			return errors.New("missing or invalid v3 server context")
		}
		var serverSVN sgp22.Version
		var stapled bool
		if len(session.Find(bertlv.ContextSpecific.Primitive(0))) != 1 || len(session.Find(bertlv.ContextSpecific.Primitive(1))) != 1 || len(session.Find(bertlv.ContextSpecific.Primitive(2))) > 1 {
			return errors.New("ambiguous or missing signed session context fields")
		}
		if session.First(bertlv.ContextSpecific.Primitive(0)).UnmarshalValue(&serverSVN) != nil || serverSVN.Major < 3 || session.First(bertlv.ContextSpecific.Primitive(1)).UnmarshalValue(wire.UnmarshalBool(&stapled)) != nil {
			return errors.New("invalid signed session context")
		}
		if stapled != r.CardCapabilities.Has(sgp22v3.RSPCRLStapling) || stapled && !serverCaps.Has(0) {
			return errors.New("inconsistent session CRL stapling")
		}
		if stapled != (r.CRLList != nil) {
			return errors.New("server CRL list does not match signed session context")
		}
	}
	newCI := session.First(bertlv.ContextSpecific.Primitive(2))
	if oldCI == (newCI != nil) || oldCI && len(r.UsedIssuer.Value) != 20 || newCI != nil && len(newCI.Value) != 20 {
		return errors.New("expected one 20-byte signing CI identifier")
	}
	if chain := r.OtherCertsInChain; chain != nil {
		if !hasTag(chain, bertlv.ContextSpecific.Constructed(1)) || len(chain.Children) < 1 || len(chain.Children) > 2 || r.CardCapabilities != nil && !r.CardCapabilities.Has(sgp22v3.RSPCertificateChain) {
			return errors.New("invalid or unsupported server certificate chain")
		}
		for _, cert := range chain.Children {
			if !hasTag(cert, bertlv.Universal.Constructed(16)) {
				return errors.New("invalid server certificate in chain")
			}
		}
	}
	if r.CRLList != nil && !hasTag(r.CRLList, bertlv.ContextSpecific.Constructed(2)) {
		return errors.New("invalid server CRL list")
	}
	if oid == "" {
		return nil
	}
	return verifyCertificateOID(r.Certificate, oid)
}

func verifyCertificateOID(certificate *bertlv.TLV, oid string) error {
	got, err := certificateOID(certificate)
	if err != nil {
		return err
	}
	if got != oid {
		return errors.New("authentication certificate OID does not match the expected OID")
	}
	return nil
}

// The card verifies the certificate. Reading only its extensions lets the host
// inspect the advertised identity even for a curve supported only by the card.
func certificateExtension(certificate *bertlv.TLV, oid asn1.ObjectIdentifier) ([]byte, error) {
	extensions := certificate.Select(bertlv.Universal.Constructed(16), bertlv.ContextSpecific.Constructed(3), bertlv.Universal.Constructed(16))
	if extensions == nil {
		return nil, errors.New("authentication certificate lacks extensions")
	}
	var found []byte
	for _, item := range extensions.Children {
		der, err := item.Bytes()
		if err != nil {
			return nil, err
		}
		var ext pkix.Extension
		rest, err := asn1.Unmarshal(der, &ext)
		if err != nil || len(rest) != 0 {
			return nil, errors.New("invalid certificate extension")
		}
		if ext.Id.Equal(oid) {
			if found != nil || len(ext.Value) == 0 {
				return nil, errors.New("duplicate or empty certificate extension")
			}
			found = ext.Value
		}
	}
	if found == nil {
		return nil, errors.New("missing certificate extension " + oid.String())
	}
	return found, nil
}

func certificateOID(certificate *bertlv.TLV) (string, error) {
	san, err := certificateExtension(certificate, asn1.ObjectIdentifier{2, 5, 29, 17})
	if err != nil {
		return "", err
	}
	var names []asn1.RawValue
	rest, err := asn1.Unmarshal(san, &names)
	if err != nil || len(rest) != 0 {
		return "", errors.New("invalid subjectAltName")
	}
	var registered string
	for _, name := range names {
		if name.Class != asn1.ClassContextSpecific || name.Tag != 8 || name.IsCompound {
			continue
		}
		if registered != "" {
			return "", errors.New("ambiguous certificate registeredID")
		}
		var oid x509.OID
		if err := oid.UnmarshalBinary(name.Bytes); err != nil {
			return "", err
		}
		registered = oid.String()
	}
	if registered == "" {
		return "", errors.New("missing certificate registeredID")
	}
	return registered, nil
}

func serverAuthorityKeyID(request *sgp22v3.AuthenticateServerRequest) ([]byte, error) {
	cert := request.Certificate
	if chain := request.OtherCertsInChain; chain != nil && len(chain.Children) != 0 {
		cert = chain.Children[len(chain.Children)-1]
	}
	return certificateAuthorityKeyID(cert)
}

func certificateAuthorityKeyID(certificate *bertlv.TLV) ([]byte, error) {
	raw, err := certificateExtension(certificate, asn1.ObjectIdentifier{2, 5, 29, 35})
	if err != nil {
		return nil, err
	}
	var authority bertlv.TLV
	if err := authority.UnmarshalBinary(raw); err != nil {
		return nil, err
	}
	keys := authority.Find(bertlv.ContextSpecific.Primitive(0))
	if !authority.Tag.Equal(bertlv.Universal.Constructed(16)) || len(keys) != 1 || len(keys[0].Value) != 20 {
		return nil, errors.New("invalid authentication certificate authority key identifier")
	}
	return keys[0].Value, nil
}

func validSignature(t *bertlv.TLV) bool {
	return hasTag(t, bertlv.Application.Primitive(55)) && len(t.Value) == 64
}

func hasTag(t *bertlv.TLV, tag bertlv.Tag) bool { return t != nil && t.Tag.Equal(tag) }
