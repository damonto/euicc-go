package driver

import (
	"fmt"
	"log/slog"
	"unicode/utf8"
)

type hexBytes []byte

func (b hexBytes) LogValue() slog.Value {
	return slog.StringValue(fmt.Sprintf("%X", []byte(b)))
}

func httpBodyAttr(body []byte) slog.Attr {
	if utf8.Valid(body) {
		return slog.String("body", string(body))
	}
	// A read can split a UTF-8 sequence. Preserve every byte in JSON logs too.
	return slog.Any("body_hex", hexBytes(body))
}
