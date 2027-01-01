package iso7816

import (
	"bytes"
	"context"
	"errors"
	"fmt"
)

// MEPMode identifies the jointly supported ISD-R selection and port allocation mode.
type MEPMode byte

const (
	SEP MEPMode = iota
	MEPA1
	MEPA2
	MEPB
)

var ErrPortUnavailable = errors.New("eSIM port unavailable")

func (mode MEPMode) String() string {
	switch mode {
	case SEP:
		return "sep"
	case MEPA1:
		return "a1"
	case MEPA2:
		return "a2"
	case MEPB:
		return "b"
	default:
		return fmt.Sprintf("MEPMode(%d)", byte(mode))
	}
}

func ParseMEPMode(value string) (MEPMode, error) {
	for _, mode := range [...]MEPMode{SEP, MEPA1, MEPA2, MEPB} {
		if mode.String() == value {
			return mode, nil
		}
	}
	return SEP, fmt.Errorf("%w: unknown mode %q", ErrPortUnavailable, value)
}

type portConfiguration struct {
	mode             MEPMode
	highest, command byte
}

// WithMEP configures eSIM port negotiation and proactive command handling.
func WithMEP(mode MEPMode, highestPort, commandPort byte) Option {
	return func(cfg *config) {
		cfg.ports = &portConfiguration{mode: mode, highest: highestPort, command: commandPort}
	}
}

func (c *Channel) initializePorts(ctx context.Context) error {
	p := c.ports
	if p.mode == SEP && p.highest == 0 && p.command == 0 {
		return c.initializePort(ctx)
	}
	if p.mode < MEPA1 || p.mode > MEPB || p.highest == 0 || p.highest > 31 || p.command > p.highest || p.mode != MEPB && p.command != 0 {
		return ErrPortUnavailable
	}
	enabled := p.highest
	if p.mode == MEPB {
		enabled++
	}
	cmd := []byte{0x80, 0x7c, 4, 0, 9, 0x80, 1, p.highest, 0x90, 1, byte(p.mode), 0x91, 1, enabled, 0}
	resp, err := c.tx.Transmit(ctx, cmd)
	if err != nil {
		return err
	}
	// CONFIGURE LSI is allowed once per physical activation. PC/SC can
	// retain the previous activation across independent client processes.
	if bytes.Equal(resp, []byte{0x69, 0x85}) {
		if owner, ok := c.tx.(interface{ ResetExclusive(context.Context) error }); ok {
			if err := owner.ResetExclusive(ctx); err != nil {
				return fmt.Errorf("%w: reset card before configuring LSI: %w", ErrPortUnavailable, err)
			}
			resp, err = c.tx.Transmit(ctx, cmd)
			if err != nil {
				return err
			}
		}
	}
	if !statusOK(resp) {
		return fmt.Errorf("%w: configure LSI: %X", ErrPortUnavailable, resp)
	}
	var highest, mode, count byte
	seen := map[byte]bool{}
	data := resp[:len(resp)-2]
	for len(data) > 0 {
		if len(data) < 2 || int(data[1])+2 > len(data) || data[1] == 0 || seen[data[0]] {
			return errors.New("invalid configure LSI response")
		}
		tag := data[0]
		seen[tag] = true
		value := data[2 : 2+int(data[1])]
		data = data[2+len(value):]
		switch tag {
		case 0x80:
			if len(value) != 1 {
				return ErrPortUnavailable
			}
			highest = value[0]
		case 0x90:
			mode = value[0]
		case 0x91:
			if len(value) != 1 {
				return ErrPortUnavailable
			}
			count = value[0]
		}
	}
	if !seen[0x80] || !seen[0x90] || !seen[0x91] || highest > p.highest || highest < p.command || mode != byte(p.mode) || count == 0 || count > enabled {
		return ErrPortUnavailable
	}
	capacity := highest
	if p.mode == MEPB {
		capacity++
	}
	if count > capacity {
		return ErrPortUnavailable
	}
	for port := byte(0); port <= highest; port++ {
		if err := c.selectPort(ctx, port); err != nil {
			return err
		}
		if err := c.initializePort(ctx); err != nil {
			return fmt.Errorf("initialize port %d: %w", port, err)
		}
	}
	p.highest = highest
	return c.selectPort(ctx, p.command)
}

func (c *Channel) selectPort(ctx context.Context, port byte) error {
	resp, err := c.tx.Transmit(ctx, []byte{0x80, 0x7c, 0, port})
	if err != nil {
		return err
	}
	if !statusOK(resp) {
		return fmt.Errorf("%w: select port %d: %X", ErrPortUnavailable, port, resp)
	}
	return nil
}

// initializePort advertises only the proactive commands implemented below.
func (c *Channel) initializePort(ctx context.Context) error {
	terminal := make([]byte, 5+35)
	copy(terminal, []byte{0x80, 0x10, 0, 0, 35})
	terminal[5+2] = 0x80  // REFRESH
	terminal[5+33] = 0x20 // Profile State Change
	if c.ports.mode != SEP {
		terminal[5+34] = 0x10 // LSI session request
	}
	for _, cmd := range [][]byte{[]byte(connectAPDU), terminal} {
		if _, err := c.portAPDU(ctx, cmd); err != nil {
			return err
		}
	}
	return nil
}

func (c *Channel) portAPDU(ctx context.Context, cmd []byte) ([]byte, error) {
	response, err := c.tx.Transmit(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if !statusOK(response) {
		return nil, fmt.Errorf("MEP APDU %02X failed: %X", cmd[1], response)
	}
	return response[:len(response)-2], nil
}

// handleRefresh services the short Profile State Change and LSI command
// encodings on the basic channel of the negotiated eSIM port.
func (c *Channel) handleRefresh(ctx context.Context, le byte) (resultErr error) {
	p := c.ports
	onTarget := false
	for {
		raw, err := c.portAPDU(ctx, []byte{0x80, 0x12, 0, 0, le})
		if err != nil {
			return err
		}
		if len(raw) < 11 || raw[0] != 0xd0 || int(raw[1]) != len(raw)-2 || raw[2] != 0x81 || raw[3] != 3 || !bytes.Equal(raw[7:11], []byte{0x82, 2, 0x81, 0x82}) {
			return errors.New("invalid proactive command")
		}
		lsi := raw[5] == 0x79 && raw[6] == 0 && len(raw) == 14 && raw[11] == 0x92 && raw[12] == 1 && p.mode != SEP && !onTarget && raw[13] != p.command && raw[13] <= p.highest
		refresh := raw[5] == 1 && raw[6] == 9 && len(raw) == 11
		result := byte(0)
		if !lsi && !refresh {
			result = 0x30
		}
		response := []byte{0x80, 0x14, 0, 0, 12, 0x81, 3, raw[4], raw[5], raw[6], 0x82, 2, 0x82, 0x81, 0x83, 1, result}
		if _, err := c.portAPDU(ctx, response); err != nil {
			return err
		}
		if result != 0 {
			return fmt.Errorf("unsupported proactive command %02X qualifier %02X", raw[5], raw[6])
		}
		if refresh {
			if !onTarget {
				c.channel = 0 // The card closed its logical channels on this port.
			}
			return c.initializePort(ctx)
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
			defer cancel()
			if restoreErr := c.selectPort(cleanup, p.command); restoreErr != nil {
				c.channel = 0
				resultErr = errors.Join(resultErr, restoreErr, c.Disconnect())
			}
		}()
		if err := c.selectPort(ctx, raw[13]); err != nil {
			return err
		}
		// Query the selected port for the pending proactive command and use
		// its announced length for FETCH, including on a T=0 reader.
		status, err := c.tx.Transmit(ctx, []byte{0x80, 0xf2, 0, 0x0c})
		if err != nil {
			return err
		}
		if len(status) != 2 || status[0] != 0x91 {
			return fmt.Errorf("missing proactive command on target port %d: %X", raw[13], status)
		}
		onTarget = true
		le = status[1]
	}
}

// PortConfiguration returns the active mode, highest port and ISD-R command port.
func (c *Channel) PortConfiguration() (MEPMode, byte, byte) {
	if c.ports == nil {
		return SEP, 0, 0
	}
	return c.ports.mode, c.ports.highest, c.ports.command
}

// PortProvider exposes the eSIM port configuration negotiated by the transport.
type PortProvider interface{ PortConfiguration() (MEPMode, byte, byte) }

// Profile State Change REFRESH closes logical channels on the affected port.
// The caller can still close its session or issue another plain ISD-R APDU.
func (c *Channel) commandAfterRefresh(ctx context.Context, cmd []byte) ([]byte, error) {
	if c.presented == 0 || c.channel == c.presented || len(cmd) == 0 {
		return cmd, nil
	}
	cla := cmd[0]
	channel := cla & 3
	secure := cla&0x0c != 0
	if cla&0x40 != 0 {
		channel = 4 + (cla & 15)
		secure = cla&0x20 != 0
	}
	if channel != c.presented {
		return cmd, nil
	}
	if secure {
		return nil, errors.New("secure messaging session ended by eSIM port REFRESH")
	}
	if c.channel == 0 {
		id, err := c.openChannel(ctx)
		if err != nil {
			return nil, err
		}
		c.channel = id
		if err := c.selectAID(ctx, id, c.aid); err != nil {
			return nil, errors.Join(err, c.Disconnect())
		}
	}
	if c.channel == c.presented {
		return cmd, nil
	}
	out := bytes.Clone(cmd)
	var err error
	out[0], err = classByteForChannel(cla&0x90, c.channel)
	return out, err
}
