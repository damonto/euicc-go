package sgp22

import "github.com/damonto/euicc-go/bertlv"

// ProfileV3Fields contains optional SGP.22 v3 profile fields.
type ProfileV3Fields struct {
	ServiceProviderMessage    *LocalisedTextMessage
	RPMConfiguration          *RPMConfiguration
	DeviceChangeConfiguration *DeviceChangeConfiguration
	EnabledOnESIMPort         *byte
}

// LocalisedTextMessage is the provider's message for the current consent request.
type LocalisedTextMessage struct {
	LanguageTag string
	Message     string
}

type RPMConfiguration struct {
	ManagingDPs     []ManagingDP
	PollingAddress  string
	AllowedCI       []byte
	ProfileOwnerOID string
}

type ManagingDP struct {
	OID          string
	Operations   CapabilityBits
	MetadataTags []bertlv.Tag
}

// DeviceChangeConfiguration holds the selected requestToDp or usingStoredAc branch.
type DeviceChangeConfiguration struct {
	SMDPAddress, ActivationCode                string
	AllowedCI                                  []byte
	EIDRequired, TACRequired, DeleteOldProfile bool
}
