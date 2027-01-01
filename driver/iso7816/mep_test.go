package iso7816

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestMEPRefreshUsesTargetPortAndRestoresCommandPort(t *testing.T) {
	for _, test := range []struct {
		name            string
		mode            MEPMode
		command, target byte
	}{
		{"A1", MEPA1, 0, 2},
		{"A2", MEPA2, 0, 1},
		{"B", MEPB, 1, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			ok := []byte{0x90, 0}
			fake := &fakeTransmitter{responses: [][]byte{
				{0xbf, 0x31, 0, 0x91, 14},
				{0xd0, 12, 0x81, 3, 5, 0x79, 0, 0x82, 2, 0x81, 0x82, 0x92, 1, test.target, 0x90, 0},
				ok, ok, {0x91, 11},
				{0xd0, 9, 0x81, 3, 6, 1, 9, 0x82, 2, 0x81, 0x82, 0x90, 0},
				ok, ok, ok, ok,
			}}
			c := NewChannel(fake, WithMEP(test.mode, 2, test.command))
			got, err := c.Transmit(t.Context(), []byte{0x81, 0xc0, 0, 0, 3})
			if err != nil || !bytes.Equal(got, []byte{0xbf, 0x31, 0, 0x90, 0}) {
				t.Fatalf("reply %x: %v", got, err)
			}
			want := [][]byte{
				{0x80, 0x12, 0, 0, 14}, {0x80, 0x14, 0, 0, 12, 0x81, 3, 5, 0x79, 0, 0x82, 2, 0x82, 0x81, 0x83, 1, 0},
				{0x80, 0x7c, 0, test.target}, {0x80, 0xf2, 0, 0x0c}, {0x80, 0x12, 0, 0, 11},
				{0x80, 0x14, 0, 0, 12, 0x81, 3, 6, 1, 9, 0x82, 2, 0x82, 0x81, 0x83, 1, 0},
			}
			for i, cmd := range want {
				if !bytes.Equal(fake.requests[i+1], cmd) {
					t.Fatalf("APDU %d: %x", i+1, fake.requests[i+1])
				}
			}
			if !bytes.Equal(fake.requests[9], []byte{0x80, 0x7c, 0, test.command}) {
				t.Fatalf("last APDU %x", fake.requests[9])
			}
		})
	}
}

func TestConfigureRequiresReturnedHighestLSI(t *testing.T) {
	fake := &fakeTransmitter{responses: [][]byte{{0x90, 2, 3, 3, 0x91, 1, 1, 0x90, 0}}}
	if err := NewChannel(fake, WithMEP(MEPB, 3, 0)).Connect(t.Context()); err == nil {
		t.Fatal("accepted incomplete configuration")
	}
}

func TestMEPRestoresCommandPortAfterCancellation(t *testing.T) {
	for _, test := range []struct {
		name        string
		loseReply   bool
		failRestore bool
	}{
		{name: "after selecting target"},
		{name: "while selecting target", loseReply: true},
		{name: "command port unavailable", failRestore: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			transport := &fakeTransmitter{}
			restored := false
			transport.transmit = func(requestCtx context.Context, command []byte) ([]byte, error) {
				if err := requestCtx.Err(); err != nil {
					return nil, err
				}
				switch command[1] {
				case 0xc0:
					return []byte{0x91, 14}, nil
				case 0x12:
					return []byte{0xd0, 12, 0x81, 3, 5, 0x79, 0, 0x82, 2, 0x81, 0x82, 0x92, 1, 2, 0x90, 0}, nil
				case 0x14:
				case 0x7c:
					switch command[3] {
					case 2:
						cancel()
						if test.loseReply {
							return nil, ctx.Err()
						}
					case 0:
						if test.failRestore {
							return nil, ErrPortUnavailable
						}
						restored = true
					}
				default:
					t.Fatalf("unexpected APDU %x", command)
				}
				return []byte{0x90, 0}, nil
			}
			channel := NewChannel(transport, WithMEP(MEPA1, 2, 0))
			_, err := channel.Transmit(ctx, []byte{0x81, 0xc0, 0, 0, 3})
			if !errors.Is(err, context.Canceled) || restored == test.failRestore ||
				transport.closed != test.failRestore || errors.Is(err, ErrPortUnavailable) != test.failRestore {
				t.Fatalf("restored=%t closed=%t err=%v", restored, transport.closed, err)
			}
		})
	}
}

type exclusiveReader struct {
	fakeTransmitter
	resets     int
	resetError error
}

func (r *exclusiveReader) ResetExclusive(context.Context) error {
	r.resets++
	return r.resetError
}

func TestConfigureLSIOnRetainedActivation(t *testing.T) {
	rejected := []byte{0x69, 0x85}
	ok := []byte{0x90, 0x00}
	negotiated := []byte{0x80, 1, 1, 0x90, 1, byte(MEPA1), 0x91, 1, 1, 0x90, 0}
	resetError := errors.New("reader reset failed")
	for _, tc := range []struct {
		name       string
		responses  [][]byte
		resetError error
		wantResets int
		wantErr    bool
	}{
		{"hot opening", [][]byte{rejected, negotiated, ok, ok, ok, ok, ok, ok, ok}, nil, 1, false},
		{"reset failure", [][]byte{rejected}, resetError, 1, true},
		{"second rejection", [][]byte{rejected, rejected}, nil, 1, true},
		{"different card error", [][]byte{{0x6a, 0x80}}, nil, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &exclusiveReader{fakeTransmitter: fakeTransmitter{responses: tc.responses}, resetError: tc.resetError}
			err := NewChannel(r, WithMEP(MEPA1, 1, 0)).Connect(t.Context())
			if (err != nil) != tc.wantErr || r.resets != tc.wantResets || len(r.responses) != 0 {
				t.Fatalf("Connect() = %v, resets = %d, unused APDUs = %d", err, r.resets, len(r.responses))
			}
			if tc.wantErr && !errors.Is(err, ErrPortUnavailable) || tc.resetError != nil && !errors.Is(err, tc.resetError) {
				t.Fatalf("unexpected error chain: %v", err)
			}
			if tc.wantResets == 1 && tc.resetError == nil && !bytes.Equal(r.requests[0], r.requests[1]) {
				t.Fatal("CONFIGURE LSI changed after reset")
			}
		})
	}
}
