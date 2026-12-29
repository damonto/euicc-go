package ccid

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/damonto/euicc-go/driver"
	"github.com/damonto/euicc-go/driver/iso7816"
	wwanccid "github.com/damonto/wwan-go/ccid"
)

const defaultTimeout = 30 * time.Second

var _ driver.SmartCardChannel = (*Reader)(nil)

// Reader is a PC/SC smart card channel. Create one with New or
// NewWithReader. It is not safe for concurrent use.
type Reader struct {
	reader  string
	channel *iso7816.Channel
	options []iso7816.Option
	closed  bool
}

// New creates a CCID channel. Options configure its ISO 7816 operations.
func New(options ...iso7816.Option) *Reader {
	return NewWithReader("", options...)
}

// NewWithReader creates a CCID channel with reader preselected. Options
// configure its ISO 7816 operations.
func NewWithReader(reader string, options ...iso7816.Option) *Reader {
	return &Reader{
		reader:  reader,
		options: slices.Clone(options),
	}
}

func (c *Reader) ListReaders() ([]string, error) {
	if c.closed {
		return nil, errors.New("ccid reader is closed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	readers, err := wwanccid.ListReaders(ctx)
	if err != nil {
		return nil, fmt.Errorf("list CCID readers: %w", err)
	}
	return readers, nil
}

// SetReader selects the reader used by Connect.
func (c *Reader) SetReader(reader string) error {
	if c.closed {
		return errors.New("ccid reader is closed")
	}
	if c.channel != nil {
		return errors.New("ccid reader is connected")
	}
	c.reader = reader
	return nil
}

func (c *Reader) Connect() error {
	if c.closed {
		return errors.New("ccid reader is closed")
	}
	if c.channel != nil {
		return nil
	}
	if c.reader == "" {
		return errors.New("ccid reader is required")
	}

	channel, err := iso7816.OpenChannel(func(ctx context.Context, mode iso7816.MEPMode) (iso7816.Transmitter, error) {
		if mode == iso7816.SEP {
			return wwanccid.Open(ctx, c.reader)
		}
		// Port selection and LSI negotiation affect the entire card.
		return wwanccid.OpenExclusive(ctx, c.reader)
	}, c.options...)
	if err != nil {
		return fmt.Errorf("connect CCID reader %q: %w", c.reader, err)
	}
	c.channel = channel
	return nil
}

func (c *Reader) Disconnect() error {
	if c.closed {
		return nil
	}
	c.closed = true
	channel := c.channel
	c.channel = nil
	if channel == nil {
		return nil
	}
	return channel.Disconnect()
}

func (c *Reader) Transmit(command []byte) ([]byte, error) {
	channel, err := c.smartCardChannel()
	if err != nil {
		return nil, err
	}
	return channel.Transmit(command)
}

func (c *Reader) OpenLogicalChannel(aid []byte) (byte, error) {
	channel, err := c.smartCardChannel()
	if err != nil {
		return 0, err
	}
	return channel.OpenLogicalChannel(aid)
}

func (c *Reader) CloseLogicalChannel(logicalChannel byte) error {
	channel, err := c.smartCardChannel()
	if err != nil {
		return err
	}
	return channel.CloseLogicalChannel(logicalChannel)
}

func (c *Reader) smartCardChannel() (*iso7816.Channel, error) {
	if c.closed {
		return nil, errors.New("ccid reader is closed")
	}
	if c.channel == nil {
		return nil, errors.New("ccid reader is not connected")
	}
	return c.channel, nil
}

// PortConfiguration reports the MEP configuration of the active connection.
func (c *Reader) PortConfiguration() (iso7816.MEPMode, byte, byte) {
	if c.channel == nil {
		return iso7816.SEP, 0, 0
	}
	return c.channel.PortConfiguration()
}
