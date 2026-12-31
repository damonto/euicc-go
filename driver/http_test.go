package driver

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
)

type fakeHTTPTransport struct {
	request     *http.Request
	requestBody []byte
	response    *http.Response
	err         error
	called      bool
	idleClosed  bool
}

func (f *fakeHTTPTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	f.called = true
	f.request = request
	if request.Body != nil {
		body, err := io.ReadAll(request.Body)
		f.requestBody = body
		closeErr := request.Body.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.response == nil {
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	}
	return f.response, nil
}

func (f *fakeHTTPTransport) CloseIdleConnections() {
	f.idleClosed = true
}

type trackingBody struct {
	io.Reader
	closed   bool
	closeErr error
	reads    int
}

func (b *trackingBody) Read(p []byte) (int, error) {
	b.reads++
	return b.Reader.Read(p)
}

func (b *trackingBody) Close() error {
	b.closed = true
	return b.closeErr
}

func debugLogger(output io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func TestLoggingRoundTripperHandlesNilBodyWithoutMutatingRequest(t *testing.T) {
	transport := new(fakeHTTPTransport)
	roundTripper := newLoggingRoundTripper(x509.NewCertPool(), debugLogger(io.Discard))
	roundTripper.transport = transport
	originalURL := &url.URL{Scheme: "https", Host: "example.com", Path: "/notification"}
	request := &http.Request{Method: http.MethodGet, URL: originalURL}

	response, err := roundTripper.RoundTrip(request)
	if err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatalf("response.Body.Close() error = %v", err)
	}
	if request.URL.Host != "example.com" {
		t.Fatalf("RoundTrip() mutated original host to %q", request.URL.Host)
	}
	if transport.request.URL.Host != "example.com" {
		t.Fatalf("transport host = %q, want example.com", transport.request.URL.Host)
	}
	if request.Body != nil {
		t.Fatal("RoundTrip() replaced nil body on original request")
	}
	if response.Body != http.NoBody {
		t.Fatal("RoundTrip() replaced http.NoBody on response")
	}
}

func TestLoggingRoundTripperLogsFullMessagesOnlyAtDebugLevel(t *testing.T) {
	for _, level := range []slog.Level{slog.LevelDebug, slog.LevelInfo} {
		t.Run(level.String(), func(t *testing.T) {
			var logs bytes.Buffer
			requestData := strings.Repeat("raw-request-secret-原文", 8192)
			responseData := strings.Repeat("raw-response-secret", 8192)
			requestBody := &trackingBody{Reader: strings.NewReader(requestData)}
			responseReader := strings.NewReader(responseData)
			originalResponseBody := &trackingBody{Reader: responseReader}
			transport := &fakeHTTPTransport{response: &http.Response{
				StatusCode: http.StatusBadGateway,
				Proto:      "HTTP/1.1",
				Header:     http.Header{"Set-Cookie": {"session=response-secret"}},
				Body:       originalResponseBody,
			}}
			logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: level}))
			roundTripper := newLoggingRoundTripper(x509.NewCertPool(), logger)
			roundTripper.transport = transport
			request, err := http.NewRequest(http.MethodPost, "https://example.com/rsp?token=query-secret", requestBody)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer auth-secret")
			request.Header.Set("Cookie", "session=request-secret")
			request.Trailer = http.Header{"X-Request-Trailer": {"request-trailer-secret"}}

			response, err := roundTripper.RoundTrip(request)
			if err != nil {
				t.Fatalf("RoundTrip() error = %v", err)
			}
			responseReads := originalResponseBody.reads
			if request.Body != requestBody {
				t.Fatal("RoundTrip() replaced the caller's request body")
			}
			if level == slog.LevelDebug {
				var loggedRequest strings.Builder
				decoder := json.NewDecoder(bytes.NewReader(logs.Bytes()))
				for {
					var record struct {
						Message string `json:"msg"`
						Body    string `json:"body"`
						BodyHex string `json:"body_hex"`
					}
					err := decoder.Decode(&record)
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if record.Message == "RSP HTTP request body" {
						if record.BodyHex != "" {
							data, err := hex.DecodeString(record.BodyHex)
							if err != nil {
								t.Fatal(err)
							}
							record.Body = string(data)
						}
						loggedRequest.WriteString(record.Body)
					}
				}
				if loggedRequest.String() != requestData {
					t.Fatal("debug logs changed or truncated the request body")
				}
				for _, want := range []string{
					`"method":"POST"`, request.URL.String(),
					"Authorization", "Bearer auth-secret",
					"Cookie", "session=request-secret",
					"X-Request-Trailer", "request-trailer-secret",
					`"status":502`, "HTTP/1.1",
					"Set-Cookie", "session=response-secret",
					responseData,
				} {
					if !strings.Contains(logs.String(), want) {
						t.Fatalf("debug logs missing expected content of length %d", len(want))
					}
				}
			} else {
				if logs.Len() != 0 {
					t.Fatalf("unexpected INFO logs: %s", &logs)
				}
				if transport.request.Body != requestBody || response.Body != originalResponseBody || responseReader.Len() != len(responseData) {
					t.Fatal("RoundTrip() buffered HTTP bodies with debug disabled")
				}
			}
			responseBody, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatalf("ReadAll(response.Body) error = %v", err)
			}
			if level == slog.LevelDebug && originalResponseBody.reads != responseReads {
				t.Fatal("replaying the response read the original body again")
			}
			if err := response.Body.Close(); err != nil {
				t.Fatalf("response.Body.Close() error = %v", err)
			}
			if !requestBody.closed || !originalResponseBody.closed {
				t.Fatal("original HTTP bodies were not closed")
			}
			if string(transport.requestBody) != requestData || string(responseBody) != responseData {
				t.Fatal("HTTP logging changed body contents")
			}
		})
	}
}

func TestLoggingRoundTripperCanceledRequestDoesNotReadBody(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	body := &trackingBody{Reader: iotest.ErrReader(errors.New("unexpected body read"))}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.com", body)
	if err != nil {
		t.Fatal(err)
	}
	roundTripper := newLoggingRoundTripper(x509.NewCertPool(), debugLogger(io.Discard))
	defer roundTripper.CloseIdleConnections()
	if _, err := roundTripper.RoundTrip(request); !errors.Is(err, context.Canceled) {
		t.Fatalf("RoundTrip() error = %v, want context.Canceled", err)
	}
	if body.reads != 0 || !body.closed {
		t.Fatalf("canceled request body reads = %d, closed = %t", body.reads, body.closed)
	}
}

func TestLoggingRoundTripperPreservesBodyErrors(t *testing.T) {
	for _, direction := range []string{"request", "response"} {
		t.Run(direction, func(t *testing.T) {
			var logs bytes.Buffer
			readErr := errors.New("body read failed")
			closeErr := errors.New("body close failed")
			body := &trackingBody{
				Reader:   io.MultiReader(strings.NewReader("partial body"), iotest.ErrReader(readErr)),
				closeErr: closeErr,
			}
			transport := new(fakeHTTPTransport)
			roundTripper := newLoggingRoundTripper(x509.NewCertPool(), debugLogger(&logs))
			roundTripper.transport = transport
			request, err := http.NewRequest(http.MethodPost, "https://example.com", nil)
			if err != nil {
				t.Fatal(err)
			}
			if direction == "request" {
				request.Body = body
			} else {
				transport.response = &http.Response{StatusCode: http.StatusOK, Body: body}
			}
			response, err := roundTripper.RoundTrip(request)
			if direction == "request" {
				if !errors.Is(err, readErr) || string(transport.requestBody) != "partial body" {
					t.Fatalf("transport received body %q, error %v", transport.requestBody, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(response.Body)
				if !errors.Is(err, readErr) || string(data) != "partial body" {
					t.Fatalf("caller received body %q, error %v", data, err)
				}
				if err := response.Body.Close(); !errors.Is(err, closeErr) {
					t.Fatalf("Close() error = %v, want %v", err, closeErr)
				}
			}
			if !body.closed {
				t.Fatal("original body was not closed")
			}
			if !strings.Contains(logs.String(), "partial body") || !strings.Contains(logs.String(), readErr.Error()) {
				t.Fatalf("missing partial body or read error in logs: %s", &logs)
			}
		})
	}
}

func TestTransportRejectsCleartext(t *testing.T) {
	transport := new(fakeHTTPTransport)
	rt := &LoggingRoundTripper{transport: transport, logger: discardLogger()}
	body := &trackingBody{Reader: strings.NewReader("request")}
	req, err := http.NewRequest("POST", "http://example.com", body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RoundTrip(req); err == nil || transport.called || !body.closed {
		t.Fatal("cleartext request was not rejected before transport")
	}
}

func TestLoggingRoundTripperUsesDefaultTransportAndClosesIdleConnections(t *testing.T) {
	roundTripper := newLoggingRoundTripper(x509.NewCertPool(), discardLogger())
	transport, ok := roundTripper.transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", roundTripper.transport)
	}
	if transport.Proxy == nil || transport.IdleConnTimeout == 0 || transport.TLSHandshakeTimeout == 0 {
		t.Fatal("transport did not retain http.DefaultTransport production defaults")
	}

	fake := new(fakeHTTPTransport)
	roundTripper.transport = fake
	roundTripper.CloseIdleConnections()
	if !fake.idleClosed {
		t.Fatal("CloseIdleConnections() was not forwarded")
	}
}
