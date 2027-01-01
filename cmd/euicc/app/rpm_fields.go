package app

import (
	"fmt"
	"strings"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

var rpmFieldNamesByTag = map[string]string{
	string(sgp22.TagICCID):                         "ICCID",
	string(sgp22.TagISDPAID):                       "ISD-P AID",
	string(sgp22.TagProfileState):                  "profile state",
	string(sgp22.TagNickname):                      "nickname",
	string(sgp22.TagServiceProviderName):           "service provider name",
	string(sgp22.TagProfileName):                   "profile name",
	string(sgp22.TagProfileIconType):               "icon type",
	string(sgp22.TagProfileIcon):                   "icon",
	string(sgp22.TagProfileClass):                  "profile class",
	string(sgp22.TagNotificationConfigurationInfo): "notification configuration",
	string(sgp22.TagProfileOwner):                  "profile owner",
	string(sgp22.TagSMDPProprietaryData):           "SM-DP+ proprietary data",
	string(sgp22.TagProfilePolicyRules):            "profile policy rules",
	string(sgp22v3.TagRPMConfiguration):            "RPM configuration",
	string(sgp22v3.TagHRIServerAddress):            "HRI server address",
	string(sgp22v3.TagLPRConfiguration):            "LPR configuration",
	string(sgp22v3.TagEnterpriseConfiguration):     "enterprise configuration",
	string(bertlv.ContextSpecific.Primitive(31)):   "service description",
	string(sgp22v3.TagDeviceChangeConfiguration):   "device change configuration",
	string(sgp22.TagServiceSpecificData):           "service-specific data",
	string(sgp22v3.TagEnabledOnESIMPort):           "enabled eSIM port",
	string(bertlv.ContextSpecific.Primitive(37)):   "profile size",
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
