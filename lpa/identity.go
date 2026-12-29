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

// checkIdentity validates serverSigned1 and returns the server capabilities
// usable by this client. The eUICC verifies the signature in AuthenticateServer.
func (c *Client) checkIdentity(r *sgp22v3.AuthenticateServerRequest, host, oid string) (sgp22.CapabilityBits, error) {
	address := r.Signed1.First(bertlv.ContextSpecific.Primitive(3))
	id := r.Signed1.First(bertlv.ContextSpecific.Primitive(0))
	if !hasTag(r.Signed1, bertlv.Universal.Constructed(16)) || id == nil || len(id.Value) == 0 || len(id.Value) > 16 || !bytes.Equal(id.Value, r.TransactionID) {
		return nil, errors.New("authentication transaction ID mismatch")
	}
	if address == nil || !validFQDN(string(address.Value)) || !strings.EqualFold(string(address.Value), host) {
		return nil, errors.New("signed server address mismatch")
	}
	for _, tag := range []uint64{1, 4} {
		challenges := r.Signed1.Find(bertlv.ContextSpecific.Primitive(tag))
		if len(challenges) != 1 || len(challenges[0].Value) != 16 {
			return nil, errors.New("expected two 16-byte authentication challenges")
		}
	}
	if len(r.Signed1.Find(bertlv.ContextSpecific.Primitive(0))) != 1 || len(r.Signed1.Find(bertlv.ContextSpecific.Primitive(3))) != 1 {
		return nil, errors.New("ambiguous signed server identity")
	}
	if !validSignature(r.Signature1) || !hasTag(r.Certificate, bertlv.Universal.Constructed(16)) {
		return nil, errors.New("incomplete authentication response")
	}
	if r.UsedIssuer != nil && !hasTag(r.UsedIssuer, bertlv.Universal.Primitive(4)) {
		return nil, errors.New("invalid CI key identifier")
	}
	ci := r.Signed1.Select(bertlv.ContextSpecific.Constructed(5), bertlv.ContextSpecific.Primitive(2))
	if r.UsedIssuer != nil && len(r.UsedIssuer.Value) > 0 {
		if ci != nil {
			return nil, errors.New("ambiguous signing CI identifier")
		}
		ci = r.UsedIssuer
	}
	if ci == nil || len(ci.Value) != 20 {
		return nil, errors.New("expected one 20-byte signing CI identifier")
	}
	if oid != "" {
		if err := verifyCertificateOID(r.Certificate, oid); err != nil {
			return nil, err
		}
	}
	return c.checkServerContext(r)
}

func (c *Client) checkServerContext(r *sgp22v3.AuthenticateServerRequest) (sgp22.CapabilityBits, error) {
	if r.Signed1.First(bertlv.ContextSpecific.Primitive(5)) != nil || r.Signed1.First(bertlv.ContextSpecific.Constructed(6)) != nil {
		return nil, errors.New("invalid server context encoding")
	}
	contexts := r.Signed1.Find(bertlv.ContextSpecific.Constructed(5))
	capabilities := r.Signed1.Find(bertlv.ContextSpecific.Primitive(6))
	if len(contexts) == 0 && len(capabilities) == 0 {
		if r.CRLList != nil || r.OtherCertsInChain != nil {
			return nil, errors.New("unexpected v3 certificate data without signed server context")
		}
		return nil, nil
	}
	var serverCaps sgp22.CapabilityBits
	if len(contexts) != 1 || len(capabilities) != 1 || capabilities[0].UnmarshalValue(&serverCaps) != nil {
		return nil, errors.New("missing or invalid v3 server context")
	}
	session := contexts[0]
	versions := session.Find(bertlv.ContextSpecific.Primitive(0))
	stapling := session.Find(bertlv.ContextSpecific.Primitive(1))
	if len(versions) != 1 || len(stapling) != 1 || len(session.Find(bertlv.ContextSpecific.Primitive(2))) > 1 {
		return nil, errors.New("ambiguous or missing signed session context fields")
	}
	var serverSVN sgp22.Version
	var stapled bool
	if versions[0].UnmarshalValue(&serverSVN) != nil || serverSVN.Major < 3 || stapling[0].UnmarshalValue(wire.UnmarshalBool(&stapled)) != nil {
		return nil, errors.New("invalid signed session context")
	}
	// A server can select a signing CI in the signed context even for a v2
	// client. That selection does not enable v3 operations or extensions.
	if c.version == V2 {
		if stapled || r.CRLList != nil || r.OtherCertsInChain != nil {
			return nil, errors.New("unexpected v3 certificate data for v2 authentication")
		}
		return nil, nil
	}
	if stapled != r.CardCapabilities.Has(sgp22v3.RSPCRLStapling) || stapled && !serverCaps.Has(sgp22v3.ServerCRLStapling) {
		return nil, errors.New("inconsistent session CRL stapling")
	}
	if stapled != (r.CRLList != nil) {
		return nil, errors.New("server CRL list does not match signed session context")
	}
	if r.CRLList != nil && !hasTag(r.CRLList, bertlv.ContextSpecific.Constructed(2)) {
		return nil, errors.New("invalid server CRL list")
	}
	if chain := r.OtherCertsInChain; chain != nil {
		if r.CardCapabilities != nil && !r.CardCapabilities.Has(sgp22v3.RSPCertificateChain) {
			return nil, errors.New("card does not support server certificate chains")
		}
		if !hasTag(chain, bertlv.ContextSpecific.Constructed(1)) || len(chain.Children) < 1 || len(chain.Children) > 2 {
			return nil, errors.New("invalid or unsupported server certificate chain")
		}
		for _, cert := range chain.Children {
			if !hasTag(cert, bertlv.Universal.Constructed(16)) {
				return nil, errors.New("invalid server certificate in chain")
			}
		}
	}
	return serverCaps, nil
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
