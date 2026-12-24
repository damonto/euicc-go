package sgp22

import (
	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

type ProfileFields = sgp22.ProfileInfo[NotificationEvent]
type ProfileInfo struct {
	ProfileFields
	ServiceProviderMessage    *LocalisedTextMessage // Download metadata only.
	RPMConfiguration          *RPMConfiguration
	DeviceChangeConfiguration *DeviceChangeConfiguration
	EnabledOnESIMPort         *byte
}

func (p *ProfileInfo) UnmarshalBERTLV(t *bertlv.TLV) error {
	var parsed ProfileInfo
	if err := parsed.ProfileFields.UnmarshalBERTLV(t); err != nil {
		return err
	}
	if field := t.First(bertlv.ContextSpecific.Constructed(30)); field != nil && t.Tag.Equal(bertlv.ContextSpecific.Constructed(37)) {
		parsed.ServiceProviderMessage = new(LocalisedTextMessage)
		if err := parsed.ServiceProviderMessage.UnmarshalBERTLV(field); err != nil {
			return err
		}
	}
	if field := t.First(TagRPMConfiguration); field != nil {
		config, err := decodeRPMConfig(field)
		if err != nil {
			return err
		}
		parsed.RPMConfiguration = config
	}
	if field := t.First(TagDeviceChangeConfiguration); field != nil {
		config, err := decodeChangeConfig(field)
		if err != nil {
			return err
		}
		parsed.DeviceChangeConfiguration = config
	}
	if field := t.First(TagEnabledOnESIMPort); field != nil {
		if len(field.Value) != 1 || field.Value[0] > 31 {
			return sgp22.ErrUnexpectedTag
		}
		parsed.EnabledOnESIMPort = new(field.Value[0])
	}
	*p = parsed
	return nil
}
