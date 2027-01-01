package http

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRSPJSONBinding(t *testing.T) {
	for _, tc := range []struct {
		name, admin, content string
		ok                   bool
	}{
		{"v3.1 JSON binding", "gsma/rsp/v2.1.0", "application/json;charset=UTF-8", true},
		{"UTF-8 default", "gsma/rsp/v2.1.0", "application/json", true},
		{"legacy admin header", "gsma/rsp/v2.5.0", "application/json", true},
		{"different admin header", "gsma/rsp/v3.1.0", "application/json", true},
		{"missing admin header", "", "application/json", true},
		{"wrong encoding", "gsma/rsp/v2.1.0", "application/json;charset=iso-8859-1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Content-Type") != "application/json;charset=UTF-8" || r.Header.Get("X-Admin-Protocol") != "gsma/rsp/v2.1.0" {
					t.Errorf("request headers: %v", r.Header)
				}
				header := http.Header{"Content-Type": {tc.content}}
				if tc.admin != "" {
					header.Set("X-Admin-Protocol", tc.admin)
				}
				return &http.Response{Header: header, StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			})
			addr := &url.URL{Scheme: "https", Host: "test.example"}
			client := Client{Client: &http.Client{Transport: rt}}
			err := client.SendRequest(t.Context(), addr, struct{}{}, new(struct{}))
			if (err == nil) != tc.ok {
				t.Fatalf("got %v, want success=%t", err, tc.ok)
			}
		})
	}
}

type notificationResponse struct{}

func (notificationResponse) NotificationResponse() {}

func TestNotificationAcknowledgement(t *testing.T) {
	for _, tc := range []struct {
		name, admin, body string
		status            int
		ok                bool
	}{
		{"missing admin header", "", "", http.StatusNoContent, true},
		{"legacy admin header", "gsma/rsp/v2.5.0", "", http.StatusNoContent, true},
		{"wrong status", "", "", http.StatusOK, false},
		{"nonempty body", "", "x", http.StatusNoContent, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				header := make(http.Header)
				if tc.admin != "" {
					header.Set("X-Admin-Protocol", tc.admin)
				}
				return &http.Response{Header: header, StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			addr := &url.URL{Scheme: "https", Host: "test.example"}
			client := Client{Client: &http.Client{Transport: rt}}
			err := client.SendRequest(t.Context(), addr, struct{}{}, notificationResponse{})
			if (err == nil) != tc.ok {
				t.Fatalf("got %v, want success=%t", err, tc.ok)
			}
		})
	}
}
