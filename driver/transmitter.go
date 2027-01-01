package driver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/driver/iso7816"
	"github.com/damonto/euicc-go/sgp22"
	wwanapdu "github.com/damonto/wwan-go/apdu"
)

const (
	maxLogicalChannel  = 19
	maxMSS             = 255
	maxStoreDataBlocks = 256
)

// SmartCardChannel provides serialized access to a smart card. Driver
// constructors configure channels without opening their transports; Connect
// performs the I/O needed to establish a session. SmartCardChannel is not safe
// for concurrent use. A channel implementing ProactiveCommandPending(byte) receives
// the response length signalled by 91xx for terminal handling. Callers must serialize all operations, including
// Disconnect. Channel implementations supply the operation context for I/O errors.
type SmartCardChannel interface {
	Connect(ctx context.Context) error
	Disconnect() error
	OpenLogicalChannel(ctx context.Context, aid []byte) (byte, error)
	Transmit(ctx context.Context, command []byte) ([]byte, error)
	CloseLogicalChannel(channel byte) error
}

// ErrCommandNotSent means no APDU of this command was dispatched.
var ErrCommandNotSent = errors.New("card command not sent")

// ErrResponseIncomplete means the card requested GET RESPONSE and its reply could not be read.
var ErrResponseIncomplete = errors.New("card response incomplete")

// Transmitter exchanges BER-TLV commands with an eUICC. It is not safe for
// concurrent use; callers must serialize Transmit, TransmitRaw, and Close.
type Transmitter interface {
	sgp22.Transmitter
	Close() error
}

type cardTransmitter struct {
	mss            int
	channel        SmartCardChannel
	logicalChannel byte
	logger         *slog.Logger
}

// NewTransmitter connects to channel and opens a logical channel for AID.
// The transmitter takes ownership of channel and disconnects it on failure or
// when Close is called. Logger must not be nil.
func NewTransmitter(ctx context.Context, logger *slog.Logger, channel SmartCardChannel, aid []byte, mss int) (Transmitter, error) {
	if channel == nil {
		return nil, errors.New("smart card channel is nil")
	}
	if mss < 1 || mss > maxMSS {
		return nil, fmt.Errorf("MSS must be between 1 and %d: got %d", maxMSS, mss)
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, channel.Disconnect())
	}
	if err := channel.Connect(ctx); err != nil {
		return nil, errors.Join(err, channel.Disconnect())
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, channel.Disconnect())
	}
	logicalChannel, err := channel.OpenLogicalChannel(ctx, aid)
	if err != nil {
		return nil, errors.Join(err, channel.Disconnect())
	}
	if logicalChannel == 0 || logicalChannel > maxLogicalChannel {
		var closeErr error
		if logicalChannel != 0 {
			closeErr = channel.CloseLogicalChannel(logicalChannel)
		}
		return nil, errors.Join(
			fmt.Errorf("logical channel %d is outside 1..%d", logicalChannel, maxLogicalChannel),
			closeErr,
			channel.Disconnect(),
		)
	}

	return &cardTransmitter{
		mss:            mss,
		channel:        channel,
		logicalChannel: logicalChannel,
		logger:         logger,
	}, nil
}

func (t *cardTransmitter) Transmit(ctx context.Context, request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	req, err := request.MarshalBERTLV()
	if err != nil {
		return errors.Join(ErrCommandNotSent, err)
	}
	command, err := req.Bytes()
	if err != nil {
		return errors.Join(ErrCommandNotSent, err)
	}
	data, err := t.TransmitRaw(ctx, command)
	if err != nil {
		return err
	}
	// Give byte-oriented responses the original encoding before parsing TLV lengths.
	if raw, ok := response.(sgp22.ResponseAPDUUnmarshaler); ok {
		return raw.UnmarshalResponseAPDU(data)
	}
	var tlv bertlv.TLV
	if err := tlv.UnmarshalBinary(data); err != nil {
		return err
	}
	return response.UnmarshalBERTLV(&tlv)
}

func (t *cardTransmitter) TransmitRaw(ctx context.Context, command []byte) ([]byte, error) {
	var responseData bytes.Buffer
	request := wwanapdu.Request{CLA: 0x80, INS: 0xE2, Le: new(byte)}
	var response wwanapdu.Response
	blockCount := 0
	if len(command) > 0 {
		blockCount = 1 + (len(command)-1)/t.mss
	}
	if blockCount > maxStoreDataBlocks {
		return nil, fmt.Errorf("%w: command requires %d STORE DATA blocks; maximum is %d", ErrCommandNotSent, blockCount, maxStoreDataBlocks)
	}
	block := 0
	for data := range slices.Chunk(command, t.mss) {
		if err := ctx.Err(); err != nil {
			if block == 0 {
				return nil, errors.Join(ErrCommandNotSent, err)
			}
			return nil, err
		}
		request.Data = data
		request.P1 = 0x11
		request.P2 = byte(block)
		if block == blockCount-1 {
			request.P1 = 0x91
		}
		var err error
		if response, err = t.transmitAPDU(ctx, &request); err != nil {
			return nil, err
		}
		block++
		responseData.Write(response.Data())
		if !response.HasMore() {
			continue
		}
		if err := t.readCommandResponse(ctx, &responseData, response.SW2()); err != nil {
			return nil, errors.Join(ErrResponseIncomplete, err)
		}
	}
	return responseData.Bytes(), nil
}

func (t *cardTransmitter) transmitAPDU(ctx context.Context, request *wwanapdu.Request) (wwanapdu.Response, error) {
	t.setChannelToCLA(request, t.logicalChannel)
	command, err := request.MarshalBinary()
	if err != nil {
		return nil, err
	}
	t.logger.DebugContext(ctx, "send APDU",
		"ins", request.INS, "length", len(command), "command", hexBytes(command))
	b, err := t.channel.Transmit(ctx, command)
	if err == nil && len(b) < 2 {
		err = errors.New("missing APDU status word")
	}
	if err != nil {
		t.logger.DebugContext(ctx, "receive APDU",
			"length", len(b), "response", hexBytes(b), "error", err)
		return nil, err
	}
	response := wwanapdu.Response(b)
	if response.SW1() == 0x91 {
		if listener, ok := t.channel.(interface{ ProactiveCommandPending(byte) }); ok {
			listener.ProactiveCommandPending(response.SW2())
		}
	}
	t.logger.DebugContext(ctx, "receive APDU",
		"status", fmt.Sprintf("%04X", response.SW()), "length", len(b), "response", hexBytes(b))
	if !response.OK() && response.SW1() != 0x91 && !response.HasMore() {
		err = wwanapdu.StatusError{SW: response.SW()}
	}
	return response, err
}

func (t *cardTransmitter) setChannelToCLA(request *wwanapdu.Request, channel byte) {
	if channel < 4 {
		request.CLA = (request.CLA & 0x9C) | channel
	} else if channel < 20 {
		request.CLA = (request.CLA & 0xB0) | 0x40 | (channel - 4)
	}
}

func (t *cardTransmitter) readCommandResponse(ctx context.Context, responseData *bytes.Buffer, le byte) error {
	var err error
	var request wwanapdu.Request
	var response wwanapdu.Response
	request.CLA = 0x80
	request.INS = 0xC0
	request.Le = &le
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if response, err = t.transmitAPDU(ctx, &request); err != nil {
			return err
		}
		responseData.Write(response.Data()) // bytes.Buffer.Write always returns a nil error.
		if !response.HasMore() {
			break
		}
		*request.Le = response.SW2()
	}
	return nil
}

func (t *cardTransmitter) Close() error {
	return errors.Join(
		t.channel.CloseLogicalChannel(t.logicalChannel),
		t.channel.Disconnect(),
	)
}

func (t *cardTransmitter) PortConfiguration() (iso7816.MEPMode, byte, byte) {
	if p, ok := t.channel.(iso7816.PortProvider); ok {
		return p.PortConfiguration()
	}
	return iso7816.SEP, 0, 0
}
