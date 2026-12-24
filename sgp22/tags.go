package sgp22

import "github.com/damonto/euicc-go/bertlv"

var (
	TagICCID                         = bertlv.Application.Primitive(26)
	TagISDPAID                       = bertlv.Application.Primitive(15)
	TagProfileState                  = bertlv.ContextSpecific.Primitive(112)
	TagNickname                      = bertlv.ContextSpecific.Primitive(16)
	TagServiceProviderName           = bertlv.ContextSpecific.Primitive(17)
	TagProfileName                   = bertlv.ContextSpecific.Primitive(18)
	TagProfileIconType               = bertlv.ContextSpecific.Primitive(19)
	TagProfileIcon                   = bertlv.ContextSpecific.Primitive(20)
	TagProfileClass                  = bertlv.ContextSpecific.Primitive(21)
	TagNotificationConfigurationInfo = bertlv.ContextSpecific.Constructed(22)
	TagProfileOwner                  = bertlv.ContextSpecific.Constructed(23)
	TagSMDPProprietaryData           = bertlv.ContextSpecific.Constructed(24)
	TagProfilePolicyRules            = bertlv.ContextSpecific.Primitive(25)
	TagNonStoredServiceSpecificData  = bertlv.ContextSpecific.Constructed(35)
	TagServiceSpecificData           = bertlv.ContextSpecific.Constructed(34)
)

// endregion
