package qcom

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	maxSlot           = 5
	maxLogicalChannel = 19
	defaultTimeout    = 30 * time.Second
)

type uimReader interface {
	ActivateSlot(ctx context.Context) error
	OpenLogicalChannel(ctx context.Context, aid []byte) (uint8, error)
	SendAPDU(ctx context.Context, channel uint8, command []byte) ([]byte, error)
	CloseLogicalChannel(ctx context.Context, channel uint8) error
	Close() error
}

type channel struct {
	reader    uimReader
	channel   uint8
	timeout   time.Duration
	connected bool
	closed    bool
}

func newChannel(reader uimReader, timeout time.Duration) *channel {
	return &channel{reader: reader, timeout: timeout}
}

func validateSlot(slot uint8) error {
	if slot < 1 || slot > maxSlot {
		return fmt.Errorf("slot must be between 1 and %d", maxSlot)
	}
	return nil
}

func (c *channel) Connect(parent context.Context) error {
	if c.closed {
		return errors.New("smart card channel is closed")
	}
	if c.connected {
		return nil
	}
	if c.reader == nil {
		return errors.New("QCOM reader is not connected")
	}
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	if err := c.reader.ActivateSlot(ctx); err != nil {
		return err
	}
	c.connected = true
	return nil
}

func (c *channel) Disconnect() error {
	if c.closed {
		return nil
	}
	var channelErr error
	if c.reader != nil && c.channel != 0 {
		channelErr = c.closeLogicalChannel(c.channel)
	}
	c.closed = true
	c.connected = false
	return errors.Join(channelErr, c.releaseReader())
}

func (c *channel) OpenLogicalChannel(parent context.Context, aid []byte) (byte, error) {
	if err := c.ensureConnected(); err != nil {
		return 0, err
	}
	if c.channel != 0 {
		return 0, fmt.Errorf("QCOM logical channel %d is already open", c.channel)
	}
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	channel, err := c.reader.OpenLogicalChannel(ctx, aid)
	if err != nil {
		return 0, err
	}
	if channel == 0 || channel > maxLogicalChannel {
		var cleanupErr error
		if channel != 0 {
			cleanupErr = c.closeLogicalChannel(channel)
		}
		return 0, errors.Join(
			fmt.Errorf("QCOM returned invalid logical channel %d", channel),
			cleanupErr,
		)
	}
	c.channel = channel
	return channel, nil
}

func (c *channel) Transmit(parent context.Context, command []byte) ([]byte, error) {
	if err := c.ensureConnected(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	response, err := c.reader.SendAPDU(ctx, c.channel, command)
	if err != nil {
		return nil, err
	}
	return response, nil
}

func (c *channel) CloseLogicalChannel(channel byte) error {
	if err := c.ensureConnected(); err != nil {
		return err
	}
	if channel == 0 || channel > maxLogicalChannel {
		return fmt.Errorf("invalid logical channel %d", channel)
	}
	return c.closeLogicalChannel(channel)
}

func (c *channel) closeLogicalChannel(channel byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	if err := c.reader.CloseLogicalChannel(ctx, channel); err != nil {
		return fmt.Errorf("close QCOM logical channel %d: %w", channel, err)
	}
	if c.channel == channel {
		c.channel = 0
	}
	return nil
}

func (c *channel) releaseReader() error {
	if c.reader == nil {
		return nil
	}
	if err := c.reader.Close(); err != nil {
		return fmt.Errorf("close QCOM reader: %w", err)
	}
	c.reader = nil
	c.connected = false
	return nil
}

func (c *channel) ensureConnected() error {
	if c.closed {
		return errors.New("smart card channel is closed")
	}
	if !c.connected || c.reader == nil {
		return errors.New("smart card channel is not connected")
	}
	return nil
}
