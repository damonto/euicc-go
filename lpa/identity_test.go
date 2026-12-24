package lpa

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"net/url"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func TestAuthenticationCertificateRegisteredID(t *testing.T) {
	oid, err := x509.ParseOID("1.3.6.1.4.1.31746")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := oid.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	names, err := asn1.Marshal([]asn1.RawValue{{Class: asn1.ClassContextSpecific, Tag: 8, Bytes: raw}})
	if err != nil {
		t.Fatal(err)
	}
	der, err := asn1.Marshal(pkix.Extension{Id: []int{2, 5, 29, 17}, Value: names})
	if err != nil {
		t.Fatal(err)
	}
	var extension bertlv.TLV
	if err := extension.UnmarshalBinary(der); err != nil {
		t.Fatal(err)
	}
	cert := children(sequence, children(sequence, children(constructed(3), children(sequence, &extension))))
	if err := verifyCertificateOID(cert, oid.String()); err != nil {
		t.Fatal(err)
	}
	if err := verifyCertificateOID(cert, "1.3.6.1"); err == nil {
		t.Fatal("accepted another registeredID")
	}
}

func TestV3CISelection(t *testing.T) {
	ci := make([]byte, 20)
	for _, legacy := range []*bertlv.TLV{nil, value(bertlv.Universal.Primitive(4), nil), value(bertlv.Universal.Primitive(4), ci)} {
		r := &sgp22v3.AuthenticateServerRequest{
			TransactionID: []byte{1}, UsedIssuer: legacy,
			Signed1:    children(sequence, value(primitive(0), []byte{1}), value(primitive(1), make([]byte, 16)), value(primitive(3), []byte("dp.example")), value(primitive(4), make([]byte, 16)), children(constructed(5), value(primitive(0), []byte{3, 1, 0}), value(primitive(1), []byte{0}), value(primitive(2), ci)), value(primitive(6), []byte{0})),
			Signature1: signature(), Certificate: children(sequence),
		}
		err := checkIdentity(r, "dp.example", "")
		if (err != nil) != (legacy != nil && len(legacy.Value) > 0) {
			t.Fatalf("legacy=%v, err=%v", legacy, err)
		}
	}
}

func TestAuthenticationRequiresNegotiatedCRLList(t *testing.T) {
	f := newDownloadFixture(t)
	address := &url.URL{Scheme: "https", Host: "dp.example"}
	init, err := f.client().InitiateAuthentication(address)
	if err != nil {
		t.Fatal(err)
	}
	req := init.CardRequest()
	req.CRLList = nil
	if _, err := f.client().AuthenticateClient(address, req); err == nil || f.authAPDU != nil {
		t.Fatal("forwarded a stapled session without a CRL list")
	}
}
