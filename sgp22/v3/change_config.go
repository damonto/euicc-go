package sgp22

import (
	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

var TagDeviceChangeConfiguration = bertlv.ContextSpecific.Constructed(32)
var TagEnabledOnESIMPort = bertlv.ContextSpecific.Primitive(36)

// DeviceChangeConfiguration holds the selected requestToDp or usingStoredAc branch.
type DeviceChangeConfiguration struct {
	SMDPAddress, ActivationCode                string
	AllowedCI                                  []byte
	EIDRequired, TACRequired, DeleteOldProfile bool
}

func decodeChangeConfig(field *bertlv.TLV) (*DeviceChangeConfiguration, error) {
	if len(field.Children) != 1 {
		return nil, sgp22.ErrUnexpectedTag
	}
	choice := field.Children[0]
	if len(choice.Children) == 0 {
		return nil, sgp22.ErrUnexpectedTag
	}
	value := choice.Children[0]
	if !value.Tag.Equal(bertlv.ContextSpecific.Primitive(0)) || len(value.Value) == 0 {
		return nil, sgp22.ErrUnexpectedTag
	}
	cfg := new(DeviceChangeConfiguration)
	switch {
	case choice.Tag.Equal(bertlv.ContextSpecific.Constructed(0)):
		cfg.SMDPAddress = string(value.Value)
	case choice.Tag.Equal(bertlv.ContextSpecific.Constructed(1)):
		cfg.ActivationCode = string(value.Value)
	default:
		return nil, sgp22.ErrUnexpectedTag
	}
	for _, v := range choice.Children[1:] {
		switch {
		case v.Tag.Equal(bertlv.ContextSpecific.Primitive(1)):
			if cfg.ActivationCode != "" {
				if len(v.Value) != 0 || cfg.DeleteOldProfile {
					return nil, sgp22.ErrUnexpectedTag
				}
				cfg.DeleteOldProfile = true
			} else {
				if len(v.Value) != 20 || cfg.AllowedCI != nil {
					return nil, sgp22.ErrUnexpectedTag
				}
				cfg.AllowedCI = v.Value
			}
		case cfg.SMDPAddress != "" && v.Tag.Equal(bertlv.ContextSpecific.Primitive(2)) && len(v.Value) == 0 && !cfg.EIDRequired:
			cfg.EIDRequired = true
		case cfg.SMDPAddress != "" && v.Tag.Equal(bertlv.ContextSpecific.Primitive(3)) && len(v.Value) == 0 && !cfg.TACRequired:
			cfg.TACRequired = true
		default:
			return nil, sgp22.ErrUnexpectedTag
		}
	}
	return cfg, nil
}
