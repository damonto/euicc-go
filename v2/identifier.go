package sgp22

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
)

// region ICCID

// ICCID represents the Integrated Circuit Card Identifier.
// The format is GSM-BCD
//
// See https://en.wikipedia.org/wiki/Binary-coded_decimal
type ICCID []byte

func NewICCID(iccid string) (ICCID, error) {
	if len(iccid) != 19 && len(iccid) != 20 {
		return nil, errors.New("ICCID must encode to 10 bytes")
	}
	return binaryCodedDecimalEncode[ICCID](iccid)
}

func (id ICCID) String() string {
	return binaryCodedDecimalDecode(id)
}

// endregion

// region IMEI

// IMEI represents the International Mobile Equipment Identity.
// The format is GSM-BCD
//
// See https://en.wikipedia.org/wiki/Binary-coded_decimal
type IMEI []byte

// NewTAC encodes the eight-digit type allocation code for DeviceInfo.
func NewTAC(tac string) (IMEI, error) {
	if len(tac) != 8 || strings.Trim(tac, "0123456789") != "" {
		return nil, errors.New("TAC must contain 8 decimal digits")
	}
	return binaryCodedDecimalEncode[IMEI](tac)
}

func NewIMEI(imei string) (IMEI, error) {
	if len(imei) != 15 || strings.Trim(imei, "0123456789") != "" {
		return nil, errors.New("IMEI must contain 15 decimal digits")
	}
	id, err := binaryCodedDecimalEncode[IMEI](imei[:14])
	if err != nil {
		return nil, err
	}
	return append(id, (imei[14]-'0')<<4|15), nil
}

func (imei IMEI) String() string {
	if len(imei) != 8 {
		return ""
	}
	return binaryCodedDecimalDecode(imei[:7]) + string(rune('0'+imei[7]>>4))
}

// endregion

func binaryCodedDecimalEncode[T ~[]byte](value string) (T, error) {
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'A' || r > 'F') && (r < 'a' || r > 'f') {
			return nil, errors.New("invalid value")
		}
	}
	if len(value)%2 != 0 {
		value += "F"
	}
	id, err := hex.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("decode binary-coded decimal: %w", err)
	}
	for index := range id {
		id[index] = (id[index]>>4)&0x0F | (id[index]<<4)&0xF0
	}
	return T(id), nil
}

func binaryCodedDecimalDecode(value []byte) string {
	id := make([]byte, len(value))
	for index := range value {
		id[index] = (value[index]>>4)&0x0F | (value[index]<<4)&0xF0
	}
	return strings.TrimSuffix(hex.EncodeToString(id), "f")
}

// region ISD-P Application Identifier

// ISDPAID represents the ISD-P Application Identifier.
type ISDPAID []byte

func (id ISDPAID) String() string {
	return strings.ToUpper(hex.EncodeToString(id))
}

// endregion

type OperatorId struct {
	PLMN, GID1, GID2 []byte
}

func (id *OperatorId) MCC() string {
	if len(id.PLMN) < 2 {
		return ""
	}
	return string([]byte{
		'0' + id.PLMN[0]&0x0f,
		'0' + id.PLMN[0]>>4,
		'0' + id.PLMN[1]&0x0f,
	})
}

func (id *OperatorId) MNC() string {
	if len(id.PLMN) < 3 {
		return ""
	}
	mnc := []byte{'0' + id.PLMN[2]&0x0f, '0' + id.PLMN[2]>>4}
	if last := id.PLMN[1] >> 4; last != 0xf {
		mnc = append(mnc, '0'+last)
	}
	return string(mnc)
}

func (id *OperatorId) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.Equal(TagProfileOwner) {
		return ErrUnexpectedTag
	}
	return id.unmarshalFields(tlv)
}

func (id *OperatorId) unmarshalFields(tlv *bertlv.TLV) error {
	plmn := tlv.First(bertlv.ContextSpecific.Primitive(0))
	if plmn == nil || len(plmn.Value) != 3 {
		return ErrUnexpectedTag
	}
	*id = OperatorId{
		PLMN: plmn.Value,
	}
	if gid1 := tlv.First(bertlv.ContextSpecific.Primitive(1)); gid1 != nil {
		id.GID1 = append([]byte{}, gid1.Value...)
	}
	if gid2 := tlv.First(bertlv.ContextSpecific.Primitive(2)); gid2 != nil {
		id.GID2 = append([]byte{}, gid2.Value...)
	}
	return nil
}
