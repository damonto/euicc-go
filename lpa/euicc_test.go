package lpa

import (
	"context"
	"testing"
)

func TestOptionsNormalizeRejectsNil(t *testing.T) {
	var opts *Options
	if err := opts.Normalize(); err == nil {
		t.Error("Options.Normalize() error = nil for nil options")
	}
	if _, err := New(t.Context(), nil); err == nil {
		t.Error("New(nil) error = nil")
	}
}

type optionsChannel struct{ connected bool }

func (c *optionsChannel) Connect(context.Context) error {
	c.connected = true
	return nil
}

func (*optionsChannel) Disconnect() error                                        { return nil }
func (*optionsChannel) OpenLogicalChannel(context.Context, []byte) (byte, error) { return 1, nil }
func (*optionsChannel) CloseLogicalChannel(byte) error                           { return nil }
func (*optionsChannel) Transmit(context.Context, []byte) ([]byte, error) {
	panic("unexpected APDU during New")
}

func TestNewRSPVersion(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts Options
		want Version
	}{
		{"default", Options{}, V2},
		{"v2", Options{Version: V2}, V2},
		{"v3", Options{Version: V3}, V3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.Channel = new(optionsChannel)
			client, err := New(t.Context(), &tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			tc.opts.Version = Version(255)
			if client.version != tc.want {
				t.Fatalf("client version = %d, want %d", client.version, tc.want)
			}
		})
	}
}

func TestNewRejectsUnknownVersionBeforeConnect(t *testing.T) {
	channel := new(optionsChannel)
	client, err := New(t.Context(), &Options{Version: Version(255), Channel: channel})
	if err == nil || client != nil || channel.connected {
		t.Fatalf("client = %v, error = %v, connected = %t", client, err, channel.connected)
	}
}
