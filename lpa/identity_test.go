package lpa

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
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
