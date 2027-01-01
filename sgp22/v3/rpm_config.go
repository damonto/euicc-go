package sgp22

import (
	"bytes"
	"unicode/utf8"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

var (
	TagRPMConfiguration        = bertlv.ContextSpecific.Constructed(26)
	TagHRIServerAddress        = bertlv.ContextSpecific.Primitive(27)
	TagLPRConfiguration        = bertlv.ContextSpecific.Constructed(28)
	TagEnterpriseConfiguration = bertlv.ContextSpecific.Constructed(29)
)

type RPMConfiguration = sgp22.RPMConfiguration
type ManagingDP = sgp22.ManagingDP

func decodeRPMConfig(field *bertlv.TLV) (*RPMConfiguration, error) {
	if len(field.Children) < 2 || len(field.Children) > 4 {
		return nil, sgp22.ErrUnexpectedTag
	}
	config := new(RPMConfiguration)
	list := field.First(bertlv.ContextSpecific.Constructed(0))
	owner := field.First(bertlv.ContextSpecific.Primitive(3))
	if list == nil || owner == nil {
		return nil, sgp22.ErrUnexpectedTag
	}
	var err error
	if config.ProfileOwnerOID, err = sgp22.DecodeOID(owner); err != nil {
		return nil, err
	}
	for _, entry := range list.Children {
		if !entry.Tag.Equal(bertlv.Universal.Constructed(16)) || len(entry.Children) < 1 || len(entry.Children) > 3 {
			return nil, sgp22.ErrUnexpectedTag
		}
		for _, child := range entry.Children {
			if len(entry.Find(child.Tag)) != 1 {
				return nil, sgp22.ErrUnexpectedTag
			}
		}
		var dp ManagingDP
		if dp.OID, err = sgp22.DecodeOID(entry.First(bertlv.ContextSpecific.Primitive(0))); err != nil {
			return nil, err
		}
		if ops := entry.First(bertlv.ContextSpecific.Primitive(1)); ops != nil {
			if err := ops.UnmarshalValue(&dp.Operations); err != nil {
				return nil, err
			}
		}
		if tags := entry.First(bertlv.Application.Primitive(28)); tags != nil {
			r := bytes.NewReader(tags.Value)
			for r.Len() > 0 {
				var tag bertlv.Tag
				if _, err := tag.ReadFrom(r); err != nil {
					return nil, err
				}
				dp.MetadataTags = append(dp.MetadataTags, tag)
			}
		}
		config.ManagingDPs = append(config.ManagingDPs, dp)
	}
	if address := field.First(bertlv.ContextSpecific.Primitive(1)); address != nil {
		if !utf8.Valid(address.Value) || len(address.Value) == 0 {
			return nil, sgp22.ErrUnexpectedTag
		}
		config.PollingAddress = string(address.Value)
	}
	if key := field.First(bertlv.ContextSpecific.Primitive(2)); key != nil {
		if len(key.Value) != 20 {
			return nil, sgp22.ErrUnexpectedTag
		}
		config.AllowedCI = bytes.Clone(key.Value)
	}
	for _, child := range field.Children {
		if len(field.Find(child.Tag)) != 1 {
			return nil, sgp22.ErrUnexpectedTag
		}
	}
	return config, nil
}
