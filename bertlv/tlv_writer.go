package bertlv

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

func (tlv *TLV) Len() int {
	n := contentLength(tlv)
	switch {
	case n < 128:
		n += 1 // 1 byte length
	case n < 256:
		n += 2 // 0x81 + 1 byte
	case n < 65536:
		n += 3 // 0x82 + 2 bytes
	case n < 16777216:
		n += 4 // 0x83 + 3 bytes
	default:
		n += 5 // Size if encoded with a 4-byte BER length.
	}
	n += len(tlv.Tag)
	return n
}

// WriteHeaderTo writes the tag and definite length, leaving the contents to
// the caller. This is useful when a protocol transports the header separately.
func (tlv *TLV) WriteHeaderTo(w io.Writer) (int64, error) {
	if tlv == nil || len(tlv.Tag) == 0 {
		return 0, errors.New("tlv: missing tag")
	}
	length := contentLength(tlv)
	switch {
	case len(tlv.Value) > 0 && tlv.Tag.Constructed():
		return 0, errors.New("tlv: constructed tag cannot have value")
	case len(tlv.Children) > 0 && tlv.Tag.Primitive():
		return 0, errors.New("tlv: primitive tag cannot have children")
	case length > 0xffffff:
		return 0, fmt.Errorf("tlv: length exceeds maximum (%d), got %d", 0xffffff, length)
	}
	encodedLength, err := marshalLength(uint32(length))
	if err != nil {
		return 0, err
	}
	n, err := w.Write(tlv.Tag)
	if err == nil && n != len(tlv.Tag) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return int64(n), err
	}
	m, err := w.Write(encodedLength)
	if err == nil && m != len(encodedLength) {
		err = io.ErrShortWrite
	}
	return int64(n + m), err
}

func (tlv *TLV) WriteTo(w io.Writer) (int64, error) {
	n, err := tlv.WriteHeaderTo(w)
	if err != nil {
		return n, err
	}
	w = &countWriter{Writer: w, Written: &n}
	if tlv.Tag.Primitive() {
		_, err := w.Write(tlv.Value)
		return n, err
	}
	for _, child := range tlv.Children {
		if child == nil {
			continue
		}
		if _, err := child.WriteTo(w); err != nil {
			return n, err
		}
	}
	return n, nil
}

func (tlv *TLV) MarshalText() ([]byte, error) {
	var buf bytes.Buffer
	encoder := base64.NewEncoder(base64.StdEncoding, &buf)
	_, writeErr := tlv.WriteTo(encoder)
	closeErr := encoder.Close()
	return buf.Bytes(), errors.Join(writeErr, closeErr)
}

func (tlv *TLV) MarshalBinary() ([]byte, error) {
	var buf bytes.Buffer
	_, err := tlv.WriteTo(&buf)
	return buf.Bytes(), err
}

func (tlv *TLV) MarshalBERTLV() (*TLV, error) {
	return tlv.Clone(), nil
}

func (tlv *TLV) Clone() *TLV {
	var cloned TLV
	cloned.Tag = make(Tag, len(tlv.Tag))
	copy(cloned.Tag, tlv.Tag)
	if tlv.Tag.Primitive() {
		cloned.Value = make([]byte, len(tlv.Value))
		copy(cloned.Value, tlv.Value)
		return &cloned
	}
	cloned.Children = make([]*TLV, 0, len(tlv.Children))
	for _, child := range tlv.Children {
		if child == nil {
			continue
		}
		cloned.Children = append(cloned.Children, child.Clone())
	}
	return &cloned
}

func (tlv *TLV) Bytes() ([]byte, error) {
	return tlv.MarshalBinary()
}
