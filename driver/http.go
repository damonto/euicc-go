package driver

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/damonto/euicc-go/http/rootci"
)

type LoggingRoundTripper struct {
	transport http.RoundTripper
	logger    *slog.Logger
}

func newLoggingRoundTripper(roots *x509.CertPool, logger *slog.Logger, esimPools ...*x509.CertPool) *LoggingRoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ForceAttemptHTTP2 = false
	transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	revocations := newRevocationChecker()
	if len(esimPools) > 0 {
		revocations.esimRoots = esimPools[0]
	}
	transport.TLSClientConfig = &tls.Config{
		RootCAs:          roots,
		MinVersion:       tls.VersionTLS12,
		MaxVersion:       tls.VersionTLS13,
		CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
		CurvePreferences: []tls.CurveID{tls.CurveP256},
		VerifyConnection: revocations.verify,
	}
	return &LoggingRoundTripper{transport: transport, logger: logger}
}

func (t *LoggingRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, errors.New("RSP requires HTTPS")
	}
	response, err := t.transport.RoundTrip(r)
	if err == nil {
		t.logger.DebugContext(r.Context(), "RSP HTTP response", "host", r.URL.Hostname(), "status", response.StatusCode)
	}
	return response, err
}

func (t *LoggingRoundTripper) CloseIdleConnections() {
	if closer, ok := t.transport.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func NewHTTPClient(logger *slog.Logger, timeout time.Duration, roots *x509.CertPool) (*http.Client, error) {
	if logger == nil {
		logger = slog.Default()
	}
	esimRoots := roots
	if roots == nil {
		var err error
		esimRoots, err = rootci.TrustedRootCAs()
		if err != nil {
			return nil, err
		}
		roots, err = rootci.TLSRootCAs()
		if err != nil {
			return nil, err
		}
	}
	return &http.Client{
		Timeout:       timeout,
		Transport:     newLoggingRoundTripper(roots.Clone(), logger, esimRoots.Clone()),
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}
