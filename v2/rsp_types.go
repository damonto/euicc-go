package sgp22

import (
	"bytes"
	"encoding/hex"
	"fmt"
)

type HexString []byte

func (h *HexString) MarshalText() ([]byte, error) {
	text := make([]byte, hex.EncodedLen(len(*h)))
	hex.Encode(text, *h)
	text = bytes.ToUpper(text)
	return text, nil
}

func (h *HexString) UnmarshalText(text []byte) error {
	if len(text) < 2 || len(text) > 32 {
		return fmt.Errorf("transaction ID must be 1..16 bytes")
	}
	dst := make([]byte, hex.DecodedLen(len(text)))
	n, err := hex.Decode(dst, text)
	if err != nil {
		return err
	}
	*h = dst[:n]
	return nil
}
