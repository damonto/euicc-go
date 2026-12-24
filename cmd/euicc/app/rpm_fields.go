package app

import (
	"fmt"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
)

var rpmFieldNamesByTag = map[string]string{
	"\x5a": "ICCID", "\x4f": "ISD-P AID", "\x9f\x70": "profile state",
	"\x90": "nickname", "\x91": "service provider name", "\x92": "profile name",
	"\x93": "icon type", "\x94": "icon", "\x95": "profile class",
	"\xb6": "notification configuration", "\xb7": "profile owner", "\xb8": "SM-DP+ proprietary data",
	"\x99": "profile policy rules", "\xba": "RPM configuration", "\x9b": "HRI server address",
	"\xbc": "LPR configuration", "\xbd": "enterprise configuration", "\x9f\x1f": "service description",
	"\xbf\x20": "device change configuration", "\xbf\x22": "service-specific data",
	"\x9f\x24": "enabled eSIM port", "\x9f\x25": "profile size",
}

func rpmFieldName(tag bertlv.Tag) string {
	if name, ok := rpmFieldNamesByTag[string(tag)]; ok {
		return name
	}
	return fmt.Sprintf("tag %X", []byte(tag))
}
func rpmFieldNames(tags []bertlv.Tag) string {
	if len(tags) == 0 {
		return "none"
	}
	names := make([]string, len(tags))
	for i, tag := range tags {
		names[i] = rpmFieldName(tag)
	}
	return strings.Join(names, ", ")
}
