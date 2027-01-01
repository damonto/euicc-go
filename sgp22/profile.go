package sgp22

import (
	"bytes"
	"encoding/base64"
	"errors"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
)

type ProfileInfo struct {
	ICCID                         ICCID
	ISDPAID                       ISDPAID
	ProfileState                  ProfileState
	ProfileNickname               string
	ServiceProviderName           string
	ProfileName                   string
	IconType                      ProfileIconType
	Icon                          ProfileIcon
	ProfileClass                  ProfileClass
	ProfileOwner                  OperatorId
	NotificationConfigurationInfo NotificationConfigurationInfo
	SMDPProprietaryData           *DPProprietaryData
	ProfilePolicyRules            ProfilePolicyRules
	ServiceSpecificData           []VendorExtension
	NonStoredServiceSpecificData  []VendorExtension
	V3                            ProfileV3Fields
	presentFields                 map[string]bool
}

// HasField reports whether the source metadata actually contained the tag,
// including optional fields whose decoded value is empty or zero.
func (p ProfileInfo) HasField(tag bertlv.Tag) bool { return p.presentFields[string(tag)] }

func (p *ProfileInfo) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	return p.Decode(tlv, NotificationEventDelete)
}

// Decode reads profile data with the notification events allowed by the protocol edition.
func (p *ProfileInfo) Decode(tlv *bertlv.TLV, maxEvent NotificationEvent) error {
	if tlv == nil {
		return ErrUnexpectedTag
	}
	parsed := ProfileInfo{
		ProfileState: ProfileStateUnknown,
		ProfileClass: ProfileClassUnknown,
		IconType:     ProfileIconTypeUnknown,
	}
	if tlv.Tag.Equal(bertlv.ContextSpecific.Constructed(37)) {
		parsed.ProfileClass = ProfileClassOperational
		if id := tlv.First(TagICCID); id == nil || len(id.Value) != 10 || tlv.First(TagProfileName) == nil || tlv.First(TagServiceProviderName) == nil {
			return errors.New("incomplete profile metadata")
		}
	} else if !tlv.Tag.Equal(p.Tag()) {
		return ErrUnexpectedTag
	}
	parsed.presentFields = make(map[string]bool, len(tlv.Children))
	for _, field := range tlv.Children {
		if field == nil || parsed.HasField(field.Tag) {
			continue
		}
		if err := parsed.unmarshalField(field, maxEvent); err != nil {
			return err
		}
		parsed.presentFields[string(field.Tag)] = true
	}
	*p = parsed
	return nil
}

func (p *ProfileInfo) unmarshalField(field *bertlv.TLV, maxEvent NotificationEvent) error {
	switch {
	case field.Tag.Equal(TagICCID):
		p.ICCID = field.Value
	case field.Tag.Equal(TagISDPAID):
		p.ISDPAID = field.Value
	case field.Tag.Equal(TagNickname):
		p.ProfileNickname = string(field.Value)
	case field.Tag.Equal(TagServiceProviderName):
		p.ServiceProviderName = string(field.Value)
	case field.Tag.Equal(TagProfileName):
		p.ProfileName = string(field.Value)
	case field.Tag.Equal(TagProfileIcon):
		p.Icon = field.Value
	case field.Tag.Equal(TagProfileIconType):
		return field.UnmarshalValue(primitive.UnmarshalInt(&p.IconType))
	case field.Tag.Equal(TagProfileState):
		return field.UnmarshalValue(primitive.UnmarshalInt(&p.ProfileState))
	case field.Tag.Equal(TagProfileClass):
		return field.UnmarshalValue(primitive.UnmarshalInt(&p.ProfileClass))
	case field.Tag.Equal(TagProfilePolicyRules):
		return field.UnmarshalValue(&p.ProfilePolicyRules)
	case field.Tag.Equal(TagProfileOwner):
		return p.ProfileOwner.UnmarshalBERTLV(field)
	case field.Tag.Equal(TagNotificationConfigurationInfo):
		return p.NotificationConfigurationInfo.Decode(field, maxEvent)
	case field.Tag.Equal(TagSMDPProprietaryData):
		p.SMDPProprietaryData = new(DPProprietaryData)
		return p.SMDPProprietaryData.UnmarshalBERTLV(field)
	case field.Tag.Equal(TagServiceSpecificData):
		var err error
		p.ServiceSpecificData, err = unmarshalVendorExtensions(field)
		return err
	case field.Tag.Equal(TagNonStoredServiceSpecificData):
		var err error
		p.NonStoredServiceSpecificData, err = unmarshalVendorExtensions(field)
		return err
	}
	return nil
}

func (*ProfileInfo) Tag() bertlv.Tag { return bertlv.Private.Constructed(3) }

type ProfileState int8

const (
	ProfileStateUnknown ProfileState = -1
	ProfileDisabled     ProfileState = 0
	ProfileEnabled      ProfileState = 1
)

func (state ProfileState) String() string {
	switch state {
	case ProfileDisabled:
		return "disabled"
	case ProfileEnabled:
		return "enabled"
	}
	return "unknown"
}

func (state ProfileState) MarshalText() ([]byte, error) {
	return []byte(state.String()), nil
}

func (state *ProfileState) UnmarshalText(text []byte) error {
	switch string(text) {
	case ProfileDisabled.String():
		*state = ProfileDisabled
	case ProfileEnabled.String():
		*state = ProfileEnabled
	case ProfileStateUnknown.String():
		*state = ProfileStateUnknown
	default:
		return errors.New("unknown profile state")
	}
	return nil
}

type ProfileIcon []byte

func (p ProfileIcon) Valid() bool    { return len(p.FileType()) > 0 }
func (p ProfileIcon) String() string { return base64.StdEncoding.EncodeToString(p) }

func (p ProfileIcon) FileType() string {
	switch {
	case bytes.HasPrefix(p, []byte("\xFF\xD8\xFF\xDB")):
		return "image/jpeg"
	case bytes.HasPrefix(p, []byte("\x89PNG")):
		return "image/png"
	}
	return ""
}

type ProfileIconType int8

const (
	ProfileIconTypeUnknown ProfileIconType = -1
	ProfileIconTypeJPG     ProfileIconType = 0
	ProfileIconTypePNG     ProfileIconType = 1
)

type ProfileClass int8

const (
	ProfileClassUnknown      ProfileClass = -1
	ProfileClassTest         ProfileClass = 0x00
	ProfileClassProvisioning ProfileClass = 0x01
	ProfileClassOperational  ProfileClass = 0x02
)

func (p ProfileClass) MarshalBinary() ([]byte, error) {
	return primitive.MarshalInt(p).MarshalBinary()
}

func (p ProfileClass) String() string {
	switch p {
	case ProfileClassTest:
		return "test"
	case ProfileClassProvisioning:
		return "provisioning"
	case ProfileClassOperational:
		return "operational"
	}
	return "unknown"
}
