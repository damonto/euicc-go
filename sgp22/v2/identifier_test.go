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
}
