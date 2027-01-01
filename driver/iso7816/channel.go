// Package iso7816 implements logical-channel APDUs for smart card transports
// that expose raw command transmission.
package iso7816

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	maxLogicalChannel      = 19
	maxShortAPDUDataLength = 255
	defaultTimeout         = 30 * time.Second
)

const connectAPDU = "\x80\xAA\x00\x00\x0A\xA9\x08\x81\x00\x82\x01\x01\x83\x01\x07"

// Transmitter exchanges raw APDUs with a smart card transport.
type Transmitter interface {
	Transmit(ctx context.Context, command []byte) ([]byte, error)
	Close() error
}

// Option configures a Channel.
type Option func(*config)

type config struct {
	ports   *portConfiguration
	timeout time.Duration
}

func applyOptions(options []Option) config {
	cfg := config{timeout: defaultTimeout}
	for _, option := range options {
		option(&cfg)
	}
	return cfg
}

// WithTimeout sets the timeout for each transport operation. A non-positive
// timeout makes operations expire immediately.
func WithTimeout(timeout time.Duration) Option {
	return func(cfg *config) {
		cfg.timeout = timeout
	}
}

// Channel manages ISO 7816 logical channels over a Transmitter.
// Channel is not safe for concurrent use.
type Channel struct {
	ports     *portConfiguration
	tx        Transmitter
	timeout   time.Duration
	channel   byte
	presented byte   // logical channel number returned to the caller
	aid       []byte // selected application to restore after a same-port REFRESH
	closed    bool
}

// NewChannel creates a logical-channel adapter over tx. Tx must not be nil.
func NewChannel(tx Transmitter, options ...Option) *Channel {
	return applyOptions(options).newChannel(tx)
}

// OpenChannel opens and initializes a logical-channel adapter. The opener
// receives the requested MEP mode so it can acquire the appropriate access.
// If initialization fails, OpenChannel closes the transport.
func OpenChannel(parent context.Context, open func(context.Context, MEPMode) (Transmitter, error), options ...Option) (*Channel, error) {
	cfg := applyOptions(options)
	mode := SEP
	if cfg.ports != nil {
		mode = cfg.ports.mode
	}
	ctx, cancel := context.WithTimeout(parent, cfg.timeout)
	tx, err := open(ctx, mode)
	cancel()
	if err != nil {
		return nil, err
	}
	channel := cfg.newChannel(tx)
	if err := channel.Connect(parent); err != nil {
		return nil, errors.Join(err, channel.Disconnect())
	}
	return channel, nil
}

func (cfg config) newChannel(tx Transmitter) *Channel {
	return &Channel{tx: tx, ports: cfg.ports, timeout: cfg.timeout}
}

// Connect initializes the eUICC transport.
func (c *Channel) Connect(parent context.Context) error {
	if c.closed {
		return errors.New("smart card channel is closed")
	}
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	if c.ports != nil {
		return c.initializePorts(ctx)
	}
	response, err := c.tx.Transmit(ctx, []byte(connectAPDU))
	if err != nil {
		return fmt.Errorf("initialize eUICC transport: %w", err)
	}
	if !statusOK(response) && !statusHasMore(response) {
		return fmt.Errorf("connect APDU: %X", response)
	}
	return nil
}

// Disconnect closes the underlying transport.
func (c *Channel) Disconnect() error {
	if c.closed {
		return nil
	}
	var channelErr error
	if c.channel != 0 {
		ctx, cancel := c.newContext()
		channelErr = c.closeLogicalChannel(ctx, c.channel)
		cancel()
	}
	c.closed = true
	closeErr := c.tx.Close()
	if closeErr != nil {
		closeErr = fmt.Errorf("close smart card transport: %w", closeErr)
	}
	return errors.Join(channelErr, closeErr)
}

// Transmit exchanges one raw APDU with the underlying transport.
func (c *Channel) Transmit(parent context.Context, command []byte) ([]byte, error) {
	if c.closed {
		return nil, errors.New("smart card channel is closed")
	}
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	command, err := c.commandAfterRefresh(ctx, command)
	if err != nil {
		return nil, err
	}
	response, err := c.tx.Transmit(ctx, command)
	if err != nil {
		return nil, err
	}
	if c.ports != nil && len(response) >= 2 && response[len(response)-2] == 0x91 {
		if err := c.handleRefresh(ctx, response[len(response)-1]); err != nil {
			return nil, fmt.Errorf("complete proactive session after card operation: %w", err)
		}
		response[len(response)-2], response[len(response)-1] = 0x90, 0
	}
	return response, nil
}

// OpenLogicalChannel opens a channel and selects AID on it.
func (c *Channel) OpenLogicalChannel(parent context.Context, aid []byte) (byte, error) {
	if c.closed {
		return 0, errors.New("smart card channel is closed")
	}
	if len(aid) > maxShortAPDUDataLength {
		return 0, fmt.Errorf("AID length %d exceeds short APDU limit", len(aid))
	}
	if c.channel != 0 || c.presented != 0 {
		return 0, errors.New("logical channel is already open")
	}
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	channel, err := c.openChannel(ctx)
	cancel()
	if err != nil {
		return 0, err
	}
	c.channel = channel
	ctx, cancel = context.WithTimeout(parent, c.timeout)
	err = c.selectAID(ctx, channel, aid)
	cancel()
	if err != nil {
		cleanupCtx, cleanupCancel := c.newContext()
		cleanupErr := c.closeLogicalChannel(cleanupCtx, channel)
		cleanupCancel()
		return 0, errors.Join(err, cleanupErr)
	}
	if c.ports != nil {
		c.presented, c.aid = channel, bytes.Clone(aid)
	}
	return channel, nil
}

// CloseLogicalChannel closes channel.
func (c *Channel) CloseLogicalChannel(channel byte) error {
	if c.closed {
		return errors.New("smart card channel is closed")
	}
	ctx, cancel := c.newContext()
	defer cancel()
	if c.presented != 0 && channel == c.presented {
		if c.channel != 0 {
			if err := c.closeLogicalChannel(ctx, c.channel); err != nil {
				return err
			}
		}
		c.presented, c.aid = 0, nil
		return nil
	}
	return c.closeLogicalChannel(ctx, channel)
}

func (c *Channel) newContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), c.timeout)
}

func (c *Channel) openChannel(ctx context.Context) (byte, error) {
	response, err := c.tx.Transmit(ctx, []byte{0x00, 0x70, 0x00, 0x00, 0x01})
	if err != nil {
		return 0, fmt.Errorf("open logical channel APDU: %w", err)
	}
	if len(response) < 3 {
		return 0, fmt.Errorf("open logical channel returned short response: %X", response)
	}
	if !statusOK(response) {
		return 0, fmt.Errorf("open logical channel: %X", response)
	}
	channel := response[0]
	if channel == 0 || channel > maxLogicalChannel {
		return 0, fmt.Errorf("open logical channel returned invalid logical channel %d", channel)
	}
	return channel, nil
}

func (c *Channel) selectAID(ctx context.Context, channel byte, aid []byte) error {
	command, err := selectAIDCommand(channel, aid)
	if err != nil {
		return err
	}
	response, err := c.tx.Transmit(ctx, command)
	if err != nil {
		return fmt.Errorf("select AID: %w", err)
	}
	if len(response) < 2 {
		return fmt.Errorf("select AID returned short response: %X", response)
	}
	if !statusOK(response) && !statusHasMore(response) {
		return fmt.Errorf("select AID: %X", response)
	}
	return nil
}

func (c *Channel) closeLogicalChannel(ctx context.Context, channel byte) error {
	if channel == 0 || channel > maxLogicalChannel {
		return fmt.Errorf("invalid logical channel %d", channel)
	}
	response, err := c.tx.Transmit(ctx, []byte{0x00, 0x70, 0x80, channel, 0x00})
	if err != nil {
		return fmt.Errorf("close logical channel APDU: %w", err)
	}
	if len(response) < 2 {
		return fmt.Errorf("close logical channel returned short response: %X", response)
	}
	if !statusOK(response) {
		return fmt.Errorf("close logical channel: %X", response)
	}
	if c.channel == channel {
		c.channel = 0
	}
	return nil
}

func selectAIDCommand(channel byte, aid []byte) ([]byte, error) {
	cla, err := classByteForChannel(0x00, channel)
	if err != nil {
		return nil, err
	}
	if len(aid) > maxShortAPDUDataLength {
		return nil, fmt.Errorf("AID length %d exceeds short APDU limit", len(aid))
	}
	command := make([]byte, 0, 5+len(aid))
	command = append(command, cla, 0xA4, 0x04, 0x00, byte(len(aid)))
	command = append(command, aid...)
	return command, nil
}

func classByteForChannel(cla, channel byte) (byte, error) {
	if channel < 4 {
		return (cla & 0x9C) | channel, nil
	}
	if channel <= maxLogicalChannel {
		return (cla & 0xB0) | 0x40 | (channel - 4), nil
	}
	return 0, fmt.Errorf("logical channel %d exceeds maximum %d", channel, maxLogicalChannel)
}

func statusOK(response []byte) bool {
	return len(response) >= 2 && response[len(response)-2] == 0x90 && response[len(response)-1] == 0x00
}

func statusHasMore(response []byte) bool {
	return len(response) >= 2 && response[len(response)-2] == 0x61
}
