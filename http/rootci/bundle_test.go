package rootci

import (
	"bytes"
	"crypto/x509"
	"testing"
)

func TestTrustedRootCAs(t *testing.T) {
	store, err := TrustedRootCAs()
	if err != nil {
		t.Fatalf("TrustedRootCAs() error = %v", err)
	}
	if store.Equal(x509.NewCertPool()) {
		t.Fatal("TrustedRootCAs() returned an empty certificate pool")
	}
}

func TestNewTrustedRootCAsRejectsInvalidBundle(t *testing.T) {
	if _, err := newTrustedRootCAs(bundle, []byte("invalid")); err == nil {
		t.Error("newTrustedRootCAs() error = nil for invalid bundle")
	}
}

func TestProductionAndTestPoolsAreSeparate(t *testing.T) {
	prod, err := TrustedRootCAs()
	if err != nil {
		t.Fatal(err)
	}
	test, err := TestRootCAs()
	if err != nil {
		t.Fatal(err)
	}
	if prod.Equal(test) {
		t.Fatal("production and test root pools are identical")
	}
	for _, id := range prod.Subjects() {
		for _, other := range test.Subjects() {
			if bytes.Equal(id, other) {
				t.Fatal("shared production and test CI")
			}
		}
	}
}
