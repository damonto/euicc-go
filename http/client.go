package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

type Client struct {
	ctx                  context.Context
	Client               *http.Client
	AdminProtocolVersion string
}

func (c *Client) NewRequest(u *url.URL, request any) (*http.Request, error) {
	if u == nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, errors.New("HTTPS server address required")
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(request); err != nil {
		return nil, err
	}
	httpRequest, err := http.NewRequestWithContext(c.context(), http.MethodPost, u.String(), &body)
	if err != nil {
		return nil, err
	}
	httpRequest.Header = c.Header()
	return httpRequest, nil
}

func (c *Client) SendRequest(u *url.URL, request, response any) (err error) {
	httpRequest, err := c.NewRequest(u, request)
	if err != nil {
		return err
	}
	httpResponse, err := c.Client.Do(httpRequest)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, httpResponse.Body.Close())
	}()
	want := http.StatusOK
	if _, ok := response.(interface{ NotificationResponse() }); ok {
		want = http.StatusNoContent
	}
	if httpResponse.StatusCode != want {
		return fmt.Errorf("unexpected HTTP status %d (expected %d)", httpResponse.StatusCode, want)
	}
	if want == http.StatusNoContent {
		var b [1]byte
		_, err := io.ReadFull(httpResponse.Body, b[:])
		if err == io.EOF {
			return nil
		}
		return errors.New("notification acknowledgement must be empty")
	}
	decoder := json.NewDecoder(httpResponse.Body)
	if err := decoder.Decode(response); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return errors.New("trailing data in HTTP response")
	}
	return nil
}

func (c *Client) Header() http.Header {
	return http.Header{
		"Content-Type":     {"application/json"},
		"User-Agent":       {"gsma-rsp-lpad"},
		"X-Admin-Protocol": {fmt.Sprintf("gsma/rsp/v%s", c.AdminProtocolVersion)},
	}
}

func (c *Client) context() context.Context {
	if c.ctx != nil {
		return c.ctx
	}
	return context.Background()
}

func (c Client) WithContext(ctx context.Context) *Client {
	c.ctx = ctx
	return &c
}
