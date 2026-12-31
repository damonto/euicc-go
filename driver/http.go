package driver

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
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
	if !t.logger.Enabled(r.Context(), slog.LevelDebug) {
		return t.transport.RoundTrip(r)
	}
	logger := t.logger.With("method", r.Method, "url", r.URL.String())
	logger.DebugContext(r.Context(), "RSP HTTP request", "host", r.Host,
		"headers", r.Header, "content_length", r.ContentLength,
		"transfer_encoding", r.TransferEncoding)
	// Keep the caller's request intact and let the transport drive body reads.
	request := *r
	if r.Body != nil && r.Body != http.NoBody {
		request.Body = &loggingRequestBody{ReadCloser: r.Body, request: r, logger: logger}
	}
	response, err := t.transport.RoundTrip(&request)
	if err != nil {
		logger.DebugContext(r.Context(), "RSP HTTP request failed", "error", err)
		return response, err
	}
	// Capture error responses even when callers close them without reading.
	body, bodyErr := bufferHTTPResponse(response)
	logger.DebugContext(r.Context(), "RSP HTTP response", "host", r.URL.Hostname(),
		"status", response.StatusCode, "protocol", response.Proto,
		"headers", response.Header, "content_length", response.ContentLength,
		"transfer_encoding", response.TransferEncoding, "trailers", response.Trailer,
		httpBodyAttr(body), "error", bodyErr)
	return response, nil
}

type loggingRequestBody struct {
	io.ReadCloser
	request *http.Request
	logger  *slog.Logger
}

func (b *loggingRequestBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.logger.DebugContext(b.request.Context(), "RSP HTTP request body", httpBodyAttr(p[:n]))
	}
	// Trailer values can change until the body reaches EOF.
	if err == io.EOF && len(b.request.Trailer) > 0 {
		b.logger.DebugContext(b.request.Context(), "RSP HTTP request trailers", "trailers", b.request.Trailer)
	}
	return n, err
}

func bufferHTTPResponse(response *http.Response) ([]byte, error) {
	if response.Body == nil || response.Body == http.NoBody {
		return nil, nil
	}
	data, err := io.ReadAll(response.Body)
	readErr := err
	if readErr == nil {
		readErr = io.EOF
	}
	response.Body = &bufferedHTTPBody{Closer: response.Body, buffer: bytes.NewReader(data), readErr: readErr}
	return data, err
}

// bufferedHTTPBody replays a response's bytes and terminal read result, while
// forwarding Close to the original body.
type bufferedHTTPBody struct {
	io.Closer
	buffer  *bytes.Reader
	readErr error
}

func (b *bufferedHTTPBody) Read(p []byte) (int, error) {
	n, err := b.buffer.Read(p)
	if err == io.EOF {
		err = b.readErr
	}
	return n, err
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
