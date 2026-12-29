package sgp22

import (
	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

type ProfileInfo struct{ sgp22.ProfileInfo }

func (p *ProfileInfo) UnmarshalBERTLV(t *bertlv.TLV) error {
	var parsed sgp22.ProfileInfo
	if err := parsed.Decode(t, sgp22.NotificationEventRPMResult); err != nil {
		return err
	}
	if field := t.First(bertlv.ContextSpecific.Constructed(30)); field != nil && t.Tag.Equal(bertlv.ContextSpecific.Constructed(37)) {
		message := new(LocalisedTextMessage)
		if err := message.UnmarshalBERTLV(field); err != nil {
			return err
		}
		parsed.V3.ServiceProviderMessage = (*sgp22.LocalisedTextMessage)(message)
	}
	if field := t.First(TagRPMConfiguration); field != nil {
		config, err := decodeRPMConfig(field)
		if err != nil {
			return err
		}
		parsed.V3.RPMConfiguration = config
	}
	if field := t.First(TagDeviceChangeConfiguration); field != nil {
		config, err := decodeChangeConfig(field)
		if err != nil {
			return err
		}
		parsed.V3.DeviceChangeConfiguration = config
	}
	if field := t.First(TagEnabledOnESIMPort); field != nil {
		if len(field.Value) != 1 || field.Value[0] > 31 {
			return sgp22.ErrUnexpectedTag
		}
		parsed.V3.EnabledOnESIMPort = new(field.Value[0])
	}
	p.ProfileInfo = parsed
	return nil
}
