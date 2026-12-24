package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

const adminProtocol = "gsma/rsp/v2.1.0"

type Client struct {
	ctx    context.Context
	Client *http.Client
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
	if httpResponse.Header.Get("X-Admin-Protocol") != adminProtocol {
		return errors.New("missing or invalid RSP admin protocol header")
	}
	if want == http.StatusNoContent {
		var b [1]byte
		_, err := io.ReadFull(httpResponse.Body, b[:])
		if err == io.EOF {
			return nil
		}
		return errors.New("notification acknowledgement must be empty")
	}
	contentType, params, err := mime.ParseMediaType(httpResponse.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "UTF-8")) {
		return errors.New("expected UTF-8 application/json response")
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
		"Content-Type":     {"application/json;charset=UTF-8"},
		"User-Agent":       {"gsma-rsp-lpad"},
		"X-Admin-Protocol": {adminProtocol},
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
