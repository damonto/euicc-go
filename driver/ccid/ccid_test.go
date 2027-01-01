package ccid

import (
	"testing"

	"github.com/damonto/euicc-go/driver/iso7816"
)

func TestSetReaderReturnsStateErrors(t *testing.T) {
	reader := &Reader{closed: true}
	if err := reader.SetReader("reader"); err == nil {
		t.Fatal("SetReader() error = nil, want closed reader error")
	}

	reader = &Reader{channel: new(iso7816.Channel)}
	if err := reader.SetReader("reader"); err == nil {
		t.Fatal("SetReader() error = nil, want connected reader error")
	}
}

func TestConnectRequiresReader(t *testing.T) {
	reader := New()
	err := reader.Connect(t.Context())
	if err == nil {
		t.Fatal("Connect() error = nil, want reader required error")
	}
	if err.Error() != "ccid reader is required" {
		t.Fatalf("Connect() error = %q, want reader required", err.Error())
	}
}
