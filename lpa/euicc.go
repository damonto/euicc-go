package lpa

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/damonto/euicc-go/driver"
	"github.com/damonto/euicc-go/http"
	"github.com/damonto/euicc-go/sgp22"
)

// Version selects the SGP.22 edition used by the LPA for RSP authentication.
type Version uint8

const (
	V2 Version = iota // SGP.22 v2.5 (default)
	V3                // SGP.22 v3.1
)

// ErrV3Required indicates that an operation requires a client configured with V3.
var ErrV3Required = errors.New("this operation requires RSP v3")

// GSMAISDRApplicationAID is the AID of the GSMA SGP.02 ISD-R application.
// See https://www.gsma.com/solutions-and-impact/technologies/esim/wp-content/uploads/2020/07/SGP.02-v4.2.pdf#page=26 (Section 2.2.3 Identification of Security Domains: AID and TAR)
var GSMAISDRApplicationAID = []byte{0xA0, 0x00, 0x00, 0x05, 0x59, 0x10, 0x10, 0xFF, 0xFF, 0xFF, 0xFF, 0x89, 0x00, 0x00, 0x01, 0x00}

// Client is the main structure for the LPA client.
type Client struct {
	HTTP *http.Client
	APDU sgp22.Transmitter

	version     Version
	transmitter driver.Transmitter
}

func (c *Client) requireV3(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.version != V3 {
		return ErrV3Required
	}
	return nil
}

// Options is the configuration for the LPA client.
type Options struct {
	// Version defaults to V2 and remains fixed for the lifetime of the client.
	Version Version
	// RootCAs overrides the public and production CI pools, for example with rootci.TestRootCAs().
	RootCAs *x509.CertPool
	// Channel is the channel for APDU communication. It is required for APDU communication.
	Channel driver.SmartCardChannel
	// AID is the application identifier for the GSMA ISD-R application. It defaults to GSMA ISD-R Application AID.
	AID []byte
	// MSS is the maximum APDU size. It defaults to 255.
	MSS int
	// Logger is the logger for the LPA client. It defaults to slog.Default().
	// Debug logs include full APDU commands and responses and HTTP headers and bodies
	// without redaction. HTTP request bodies are logged in chunks as they are sent,
	// and response bodies are buffered at debug level. Non-UTF-8 bytes use body_hex.
	Logger *slog.Logger
	// Timeout is the timeout for the HTTP client. It defaults to 30 seconds.
	Timeout time.Duration
}

func (opts *Options) validateMSS() error {
	if opts.MSS < 0 || opts.MSS > 255 {
		return fmt.Errorf("invalid maximum APDU size: %d", opts.MSS)
	}
	return nil
}

func (opts *Options) validate() error {
	if opts.Version != V2 && opts.Version != V3 {
		return fmt.Errorf("unsupported RSP version: %d", opts.Version)
	}
	if err := opts.validateMSS(); err != nil {
		return err
	}
	if opts.Channel == nil {
		return errors.New("channel is required for APDU communication")
	}
	return nil
}

func (opts *Options) setDefaults() {
	if opts.AID == nil {
		opts.AID = GSMAISDRApplicationAID
	}
	if opts.MSS == 0 {
		opts.MSS = 255
	}
	if opts.Timeout == 0 {
		opts.Timeout = 30 * time.Second
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
}

// Normalize normalizes the options by setting default values and validating them.
func (opts *Options) Normalize() error {
	if opts == nil {
		return errors.New("options are required")
	}
	opts.setDefaults()
	return opts.validate()
}

// New creates a new LPA client with the given options.
func New(ctx context.Context, opts *Options) (*Client, error) {
	var c Client
	var err error
	if err := opts.Normalize(); err != nil {
		return nil, err
	}
	c.version = opts.Version
	httpClient, err := driver.NewHTTPClient(opts.Logger, opts.Timeout, opts.RootCAs)
	if err != nil {
		return nil, err
	}
	if c.transmitter, err = driver.NewTransmitter(ctx, opts.Logger, opts.Channel, opts.AID, opts.MSS); err != nil {
		return nil, err
	}
	c.APDU = c.transmitter
	c.HTTP = &http.Client{
		Client: httpClient,
	}
	return &c, nil
}

// Close closes the LPA client and the underlying APDU transmitter.
// You should call this method when you are done using the client to release resources.
func (c *Client) Close() error {
	c.HTTP.Client.CloseIdleConnections()
	return c.transmitter.Close()
}
