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
	client := Client{version: V3}
	ci := make([]byte, 20)
	for _, issuer := range []*bertlv.TLV{nil, value(bertlv.Universal.Primitive(4), nil), value(bertlv.Universal.Primitive(4), ci)} {
		r := &sgp22v3.AuthenticateServerRequest{
			TransactionID: []byte{1}, UsedIssuer: issuer,
			Signed1:    children(sequence, value(primitive(0), []byte{1}), value(primitive(1), make([]byte, 16)), value(primitive(3), []byte("dp.example")), value(primitive(4), make([]byte, 16)), children(constructed(5), value(primitive(0), []byte{3, 1, 0}), value(primitive(1), []byte{0}), value(primitive(2), ci)), value(primitive(6), []byte{0})),
			Signature1: signature(), Certificate: children(sequence),
		}
		caps, err := client.checkIdentity(r, "dp.example", "")
		if (err != nil) != (issuer != nil && len(issuer.Value) > 0) {
			t.Fatalf("issuer=%v, err=%v", issuer, err)
		}
		if err == nil && (caps == nil || len(caps) != 0) {
			t.Fatal("lost signed context with an empty capability bit string")
		}
	}
}

func TestV2RejectsUnadvertisedCertificateData(t *testing.T) {
	f := newDownloadFixture(t)
	f.version, f.omitStapling = V2, true
	client := f.client()
	address := &url.URL{Scheme: "https", Host: "dp.example"}
	init, err := client.InitiateAuthentication(address)
	if err != nil {
		t.Fatal(err)
	}
	req := init.CardRequest()
	req.IMEI = sgp22v3.IMEI{1, 2, 3, 4}
	req.OtherCertsInChain = children(constructed(1), children(sequence))
	if _, err := client.AuthenticateClient(address, req); err == nil || f.authAPDU != nil {
		t.Fatal("v2 client accepted an unadvertised certificate chain")
	}

	f.omitStapling = false
	if _, err := client.InitiateAuthentication(address); err == nil {
		t.Fatal("v2 client accepted unadvertised CRL stapling")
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
