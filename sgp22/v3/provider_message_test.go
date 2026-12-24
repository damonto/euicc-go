package sgp22

import (
	"encoding/hex"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
)

func TestLocalisedTextMessage(t *testing.T) {
	for _, tc := range []struct{ wire, lang, text string }{
		{"be07810568656c6c6f", "en", "hello"},
		{"a10a80026672810474657374", "fr", "test"},
		{"3007810568656c6c6f", "en", "hello"},
		{"a103800178", "", ""},
		{"be038101ff", "", ""},
		{"be06810161810162", "", ""},
	} {
		bytes, err := hex.DecodeString(tc.wire)
		if err != nil {
			t.Fatal(err)
		}
		var tlv bertlv.TLV
		if err = tlv.UnmarshalBinary(bytes); err != nil {
			t.Fatal(err)
		}
		var message LocalisedTextMessage
		err = message.UnmarshalBERTLV(&tlv)
		if (err != nil) != (tc.lang == "") || message.LanguageTag != tc.lang || message.Message != tc.text {
			t.Errorf("%s => %+v, %v", tc.wire, message, err)
		}
	}
}
