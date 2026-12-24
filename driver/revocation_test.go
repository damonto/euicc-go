package driver

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/damonto/euicc-go/bertlv"
)

func testIssuer(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CI"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func TestVerifyRevocation(t *testing.T) {
	issuer, key := testIssuer(t)
	other, otherKey := testIssuer(t)
	now := time.Now()
	for _, test := range []struct {
		name                             string
		revoked                          int64
		expired, wrongSigner, public, ok bool
	}{
		{name: "current full list", ok: true}, {name: "public CA with current CRL", public: true, ok: true}, {name: "revoked public CA leaf", public: true, revoked: 2}, {name: "revoked leaf", revoked: 2}, {name: "revoked CI", revoked: 1}, {name: "stale list", expired: true}, {name: "different signing key", wrongSigner: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			list := &x509.RevocationList{Number: big.NewInt(1), ThisUpdate: now.Add(-2 * time.Hour), NextUpdate: now.Add(time.Hour)}
			if test.expired {
				list.NextUpdate = now.Add(-time.Hour)
			}
			if test.revoked != 0 {
				list.RevokedCertificateEntries = []x509.RevocationListEntry{{SerialNumber: big.NewInt(test.revoked), RevocationTime: now.Add(-time.Hour)}}
			}
			signer, priv := issuer, key
			if test.wrongSigner {
				signer, priv = other, otherKey
			}
			der, err := x509.CreateRevocationList(rand.Reader, list, signer, priv)
			if err != nil {
				t.Fatal(err)
			}
			leaf := &x509.Certificate{SerialNumber: big.NewInt(2), AuthorityKeyId: issuer.SubjectKeyId, SubjectKeyId: []byte{2}, CRLDistributionPoints: []string{"http://ci.example/crl"},
				Extensions: []pkix.Extension{{Id: []int{2, 5, 29, 15}, Critical: true}, {Id: []int{2, 5, 29, 37}, Critical: true}}}
			checker := newRevocationChecker()
			if test.public {
				checker.esimRoots = x509.NewCertPool()
				leaf.Extensions = nil
				leaf.SubjectKeyId = nil
			}
			transport := &fakeHTTPTransport{response: &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(base64.StdEncoding.EncodeToString(der)))}}
			checker.client.Transport = transport
			err = checker.verifyChain([]*x509.Certificate{leaf, issuer})
			if (err == nil) != test.ok {
				t.Fatalf("verifyChain() = %v", err)
			}
			if test.ok {
				transport.err = errors.New("offline")
				if err := checker.verifyChain([]*x509.Certificate{leaf, issuer}); err != nil {
					t.Fatalf("cached CRL: %v", err)
				}
			}
		})
	}
}

func TestFullDistributionPoint(t *testing.T) {
	uri := "http://ci.example/crl"
	name := bertlv.NewValue(bertlv.ContextSpecific.Primitive(6), []byte(uri))
	point := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0), bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0), name))
	idp := bertlv.NewChildren(bertlv.Universal.Constructed(16), point)
	encode := func() []byte {
		b, err := idp.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !fullDistributionPoint(encode(), uri) || fullDistributionPoint(encode(), uri+"2") {
		t.Fatal("distribution point did not match its URI")
	}
	idp.Children = append(idp.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), []byte{0xff}))
	if fullDistributionPoint(encode(), uri) {
		t.Fatal("scoped CRL accepted as complete")
	}
}
