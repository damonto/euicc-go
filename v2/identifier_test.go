package sgp22

import (
	"bytes"
	"testing"
)

func TestDeviceIdentifiers(t *testing.T) {
	id, err := NewIMEI("356938035643809")
	if err != nil || !bytes.Equal(id, []byte{0x53, 0x96, 0x83, 0x30, 0x65, 0x34, 0x08, 0x9f}) || id.String() != "356938035643809" {
		t.Fatalf("IMEI = %x, %v", []byte(id), err)
	}
	tac, err := NewTAC("35693803")
	if err != nil || !bytes.Equal(tac, id[:4]) {
		t.Fatalf("TAC = %x, %v", []byte(tac), err)
	}
}

func TestICCID_String(t *testing.T) {
	var iccid ICCID
	var parsed ICCID
	var err error

	// Standard ICCID
	iccid = ICCID{0x98, 0x44, 0x74, 0x68, 0x00, 0x00, 0x54, 0x37, 0x21, 0xF8}
	if got, want := iccid.String(), "8944478600004573128"; got != want {
		t.Errorf("ICCID.String() = %q, want %q", got, want)
	}
	parsed, err = NewICCID(iccid.String())
	if err != nil {
		t.Fatalf("NewICCID() error = %v", err)
	}
	if !bytes.Equal(parsed, iccid) {
		t.Errorf("NewICCID() = % X, want % X", parsed, iccid)
	}

	// Non-standard ICCID
	// 89860110F9900160570
	iccid = ICCID{0x98, 0x68, 0x10, 0x01, 0x9F, 0x09, 0x10, 0x06, 0x75, 0xF0}
	if got, want := iccid.String(), "89860110f9900160570"; got != want {
		t.Errorf("ICCID.String() = %q, want %q", got, want)
	}
	parsed, err = NewICCID(iccid.String())
	if err != nil {
		t.Fatalf("NewICCID() error = %v", err)
	}
	if !bytes.Equal(parsed, iccid) {
		t.Errorf("NewICCID() = % X, want % X", parsed, iccid)
	}
}

func TestFullLengthICCIDRoundTrip(t *testing.T) {
	for _, digits := range []string{"89860110999001605701", "89860110f99001605701"} {
		id, err := NewICCID(digits)
		if err != nil {
			t.Fatal(err)
		}
		if got := id.String(); got != digits {
			t.Errorf("ICCID.String() = %q, want %q", got, digits)
		}
	}
}
