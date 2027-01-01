package lpa

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"net/url"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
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
		r := &serverAuthentication{InitiateAuthenticationResponse: &sgp22.InitiateAuthenticationResponse{
			TransactionID: []byte{1}, UsedIssuer: issuer,
			Signed1:    children(sequence, value(primitive(0), []byte{1}), value(primitive(1), make([]byte, 16)), value(primitive(3), []byte("dp.example")), value(primitive(4), make([]byte, 16)), children(constructed(5), value(primitive(0), []byte{3, 1, 0}), value(primitive(1), []byte{0}), value(primitive(2), ci)), value(primitive(6), []byte{0})),
			Signature1: signature(), Certificate: children(sequence),
		}}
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
	f.editInitiateReply = func(reply map[string]any) {
		reply["otherCertsInChain"] = children(constructed(1), children(sequence))
	}
	if _, err := client.initiateAuthentication(t.Context(), address, "", ""); err == nil || f.authAPDU != nil {
		t.Fatal("v2 client accepted an unadvertised certificate chain")
	}

	f.editInitiateReply, f.omitStapling = nil, false
	if _, err := client.initiateAuthentication(t.Context(), address, "", ""); err == nil {
		t.Fatal("v2 client accepted unadvertised CRL stapling")
	}
}

func TestAuthenticationRequiresNegotiatedCRLList(t *testing.T) {
	f := newDownloadFixture(t)
	address := &url.URL{Scheme: "https", Host: "dp.example"}
	f.editInitiateReply = func(reply map[string]any) { delete(reply, "crlList") }
	if _, err := f.client().initiateAuthentication(t.Context(), address, "", ""); err == nil || f.authAPDU != nil {
		t.Fatal("accepted a stapled session without a CRL list")
	}
}

func TestDeviceChangeResultsDependOnAuthenticationContext(t *testing.T) {
	session := rspSession{id: []byte{1}, serverCaps: sgp22.CapabilityBits{}}
	wire := &sgp22.AuthenticateClientResponse{
		TransactionID: session.id,
		Signed4:       children(sequence, value(primitive(0), session.id)),
		Signature4:    signature(),
	}
	for _, contextKind := range []sgp22v3.AuthenticationContext{sgp22v3.ContextDeviceChange, sgp22v3.ContextProfileRecovery} {
		reply, err := session.finishAuthentication(t.Context(), &serverAuthentication{ContextKind: contextKind}, wire, sgp22.CancelSessionReasonUndefined)
		if err != nil {
			t.Fatal(err)
		}
		_, isRecovery := reply.operation.(profileRecoveryAuthorization)
		_, isTransfer := reply.operation.(deviceChangeAuthorization)
		if isRecovery != (contextKind == sgp22v3.ContextProfileRecovery) || isTransfer != (contextKind == sgp22v3.ContextDeviceChange) {
			t.Fatalf("context %d produced %T", contextKind, reply.operation)
		}
	}
	result := signedOperation{kind: signedDeviceChangeWait}
	if _, err := session.validateOperation(&serverAuthentication{ContextKind: sgp22v3.ContextProfileRecovery}, new(sgp22.AuthenticateClientResponse), result); err == nil {
		t.Fatal("accepted a transfer wait response for profile recovery")
	}
}
