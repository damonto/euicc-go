package sgp22

import (
	"unicode/utf8"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

// LocalisedTextMessage is the provider's message for the current consent request.
type LocalisedTextMessage struct {
	LanguageTag string
	Message     string
}

func (m *LocalisedTextMessage) UnmarshalBERTLV(t *bertlv.TLV) error {
	if t == nil || (!t.Tag.Equal(bertlv.ContextSpecific.Constructed(30)) && !t.Tag.Equal(bertlv.ContextSpecific.Constructed(1)) && !t.Tag.Equal(bertlv.Universal.Constructed(16))) {
		return sgp22.ErrUnexpectedTag
	}
	fields := t.Children
	language := "en"
	if len(fields) == 2 {
		tag := fields[0]
		if !tag.Tag.Equal(bertlv.ContextSpecific.Primitive(0)) || len(tag.Value) == 0 || !utf8.Valid(tag.Value) {
			return sgp22.ErrUnexpectedTag
		}
		language = string(tag.Value)
		fields = fields[1:]
	}
	if len(fields) != 1 || !fields[0].Tag.Equal(bertlv.ContextSpecific.Primitive(1)) || !utf8.Valid(fields[0].Value) {
		return sgp22.ErrUnexpectedTag
	}
	*m = LocalisedTextMessage{LanguageTag: language, Message: string(fields[0].Value)}
	return nil
}
