package bertlv

import (
	"errors"
	"fmt"
	"io"
)

func marshalLength(n uint32) ([]byte, error) {
	switch {
	case n < 128:
		return []byte{byte(n)}, nil
	case n < 256:
		return []byte{0x81, byte(n)}, nil
	case n < 65536:
		return []byte{0x82, byte(n >> 8), byte(n)}, nil
	case n < 16777216:
		return []byte{0x83, byte(n >> 16), byte(n >> 8), byte(n)}, nil
	}
	return nil, fmt.Errorf("TLV length %d exceeds 3-byte limit", n)
}

func readLength(r io.Reader) (uint32, error) {
	var buf [3]byte
	if n, err := io.ReadFull(r, buf[:1]); err != nil {
		return 0, fmt.Errorf("read length: expected 1 bytes, got %d", n)
	}
	prefix := buf[0]
	if prefix < 0x80 {
		return uint32(prefix), nil
	}
	width := int(prefix & 0x7f)
	if width == 0 || width > len(buf) {
		return 0, errors.New("read length: unsupported length encoding")
	}
	if n, err := io.ReadFull(r, buf[:width]); err != nil {
		return 0, fmt.Errorf("read length: expected %d bytes, got %d", width, n)
	}
	var value uint32
	for _, b := range buf[:width] {
		value = value<<8 | uint32(b)
	}
	return value, nil
}

func contentLength(tlv *TLV) int {
	if tlv.Tag.Primitive() {
		return len(tlv.Value)
	}
	var n int
	for _, child := range tlv.Children {
		if child == nil {
			continue
		}
		n += child.Len()
	}
	return n
}
