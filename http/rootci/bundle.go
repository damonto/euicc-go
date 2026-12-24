//go:generate curl -L -o bundle.pem https://euicc-manual.osmocom.org/docs/pki/ci/bundle.pem
//go:generate curl -L -o bundle-tests.pem https://euicc-manual.osmocom.org/docs/pki/ci/bundle-tests.pem

package rootci

import (
	"crypto/x509"
	_ "embed"
	"errors"
)

//go:embed bundle.pem
var bundle []byte

//go:embed bundle-tests.pem
var bundleTests []byte

var productionRoots, productionErr = newTrustedRootCAs(bundle)
var testRoots, testErr = newTrustedRootCAs(bundleTests)

func newTrustedRootCAs(bundles ...[]byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	for _, data := range bundles {
		if !pool.AppendCertsFromPEM(data) {
			return nil, errors.New("invalid CI root bundle")
		}
	}
	return pool, nil
}

func TrustedRootCAs() (*x509.CertPool, error) {
	if productionErr != nil {
		return nil, productionErr
	}
	return productionRoots.Clone(), nil
}

// TestRootCAs returns the test-environment CI pool for explicit opt-in.
func TestRootCAs() (*x509.CertPool, error) {
	if testErr != nil {
		return nil, testErr
	}
	return testRoots.Clone(), nil
}

// TLSRootCAs includes both trust-anchor families permitted on ES9+ and ES11.
func TLSRootCAs() (*x509.CertPool, error) {
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, err
	}
	if !pool.AppendCertsFromPEM(bundle) {
		return nil, errors.New("invalid production CI root bundle")
	}
	return pool, nil
}
