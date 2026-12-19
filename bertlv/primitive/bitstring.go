package primitive

import (
	"encoding"
	"errors"
)

type BitString []bool

func (bits BitString) String() string {
	values := make([]byte, len(bits))
	for index, bit := range bits {
		if values[index] = '0'; bit {
			values[index] = '1'
		}
	}
	return string(values)
}

func UnmarshalBitString(bits *[]bool) encoding.BinaryUnmarshaler {
	return Unmarshaler(func(data []byte) error {
		if len(data) == 0 {
			return errors.New("missing unused bits octet")
		}
		paddingBits := int(data[0])
		if paddingBits > 7 ||
			len(data) == 1 && paddingBits > 0 ||
			data[len(data)-1]&((1<<data[0])-1) != 0 {
			return errors.New("invalid padding bits")
		}

		bitLength := (len(data)-1)*8 - paddingBits
		data = data[1:]
		flags := make([]bool, bitLength)
		var x byte
		for i := range bitLength {
			x = 7 - byte(i%8)
			flags[i] = data[i/8]>>x&0b1 == 0b1
		}
		*bits = flags
		return nil
	})
}

func MarshalBitString(bits []bool) encoding.BinaryMarshaler {
	return Marshaler(func() ([]byte, error) {
		data := make([]byte, (len(bits)+7)/8+1)
		paddingBits := (8 - len(bits)%8) % 8
		data[0] = byte(paddingBits)

		var x byte
		var offset int
		for index := range bits {
			offset = index / 8
			if x = 7 - byte(index%8); bits[index] {
				data[1+offset] |= 0b1 << x
			}
		}
		return data, nil
	})
}

// MarshalNamedBits encodes an ASN.1 named bit list using DER (X.690 §11.2.2).
func MarshalNamedBits(bits []bool) encoding.BinaryMarshaler {
	for len(bits) > 0 && !bits[len(bits)-1] {
		bits = bits[:len(bits)-1]
	}
	return MarshalBitString(bits)
}
