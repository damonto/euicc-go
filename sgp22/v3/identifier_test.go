package sgp22

import (
	"bytes"
	"testing"
)

func TestDeviceIdentifiers(t *testing.T) {
	if _, err := NewIMEI("123456789012348"); err == nil {
		t.Fatal("accepted incorrect check digit")
	}
	id, err := NewIMEI("356938035643809")
	if err != nil || !bytes.Equal(id, []byte{0x53, 0x96, 0x83, 0x30, 0x65, 0x34, 0x08, 0xf9}) || id.String() != "356938035643809" {
		t.Fatalf("IMEI = %x, %v", []byte(id), err)
	}
}
