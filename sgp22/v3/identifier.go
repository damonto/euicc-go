package sgp22

import (
	"errors"
	"strings"

	"github.com/damonto/euicc-go/sgp22"
)

// region IMEI

// IMEI represents the International Mobile Equipment Identity.
// The format is GSM-BCD
//
// See https://en.wikipedia.org/wiki/Binary-coded_decimal
type IMEI []byte

func NewIMEI(imei string) (IMEI, error) {
	if len(imei) != 15 || strings.Trim(imei, "0123456789") != "" {
		return nil, errors.New("IMEI must contain 15 decimal digits")
	}
	sum := 0
	for i := range len(imei) {
		digit := int(imei[i] - '0')
		if i%2 == 1 {
			digit *= 2
			if digit >= 10 {
				digit -= 9
			}
		}
		sum += digit
	}
	if sum%10 != 0 {
		return nil, errors.New("incorrect IMEI check digit")
	}
	id, err := sgp22.EncodeBCD(imei[:14])
	if err != nil {
		return nil, err
	}
	return append(id, 0xf0|(imei[14]-'0')), nil
}

func (imei IMEI) String() string {
	if len(imei) != 8 {
		return ""
	}
	return sgp22.DecodeBCD(imei[:7]) + string(rune('0'+(imei[7]&15)))
}

// endregion
