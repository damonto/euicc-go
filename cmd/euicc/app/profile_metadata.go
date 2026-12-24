package app

import (
	"fmt"
	"strings"

	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

// ProfileMetadata is populated by the single-profile detail query. For slices,
// omitzero retains a reported empty list while omitting an absent tag.
type ProfileMetadata struct {
	Owner                *ProfileOwner        `json:"owner,omitempty"`
	PolicyRules          *PolicyRules         `json:"policy_rules,omitempty"`
	Notifications        []NotificationConfig `json:"notification_configuration,omitzero"`
	IconType             string               `json:"icon_type,omitempty"`
	IconBase64           *string              `json:"icon_base64,omitempty"`
	SMDPData             *ProprietaryData     `json:"smdp_proprietary_data,omitempty"`
	ServiceData          []ServiceData        `json:"service_specific_data,omitzero"`
	NonStoredServiceData []ServiceData        `json:"non_stored_service_specific_data,omitzero"`
}

type ProfileOwner struct {
	MCC  string  `json:"mcc"`
	MNC  string  `json:"mnc"`
	PLMN string  `json:"plmn_hex"`
	GID1 *string `json:"gid1_hex,omitempty"`
	GID2 *string `json:"gid2_hex,omitempty"`
}

type PolicyRules struct {
	UpdateControl       bool `json:"update_control"`
	DisablingNotAllowed bool `json:"disabling_not_allowed"`
	DeletionNotAllowed  bool `json:"deletion_not_allowed"`
}

type NotificationConfig struct {
	Address    string   `json:"address"`
	Operations []string `json:"operations"`
}

type ProprietaryData struct {
	OID              string   `json:"oid"`
	AdditionalFields []string `json:"additional_fields_hex"`
}

type ServiceData struct {
	OID  string `json:"oid"`
	Data string `json:"data_hex"`
}

func optionalHex(value []byte) *string {
	if value == nil {
		return nil
	}
	return new(fmt.Sprintf("%X", value))
}

func serviceData(entries []sgp22.VendorExtension) []ServiceData {
	values := make([]ServiceData, len(entries))
	for i, entry := range entries {
		values[i] = ServiceData{OID: entry.OID, Data: fmt.Sprintf("%X", entry.Data)}
	}
	return values
}

func profileMetadata(p *sgp22v3.ProfileInfo) *ProfileMetadata {
	m := new(ProfileMetadata)
	if p.HasField(sgp22.TagProfileOwner) {
		owner := p.ProfileOwner
		m.Owner = &ProfileOwner{MCC: owner.MCC(), MNC: owner.MNC(), PLMN: fmt.Sprintf("%X", owner.PLMN),
			GID1: optionalHex(owner.GID1), GID2: optionalHex(owner.GID2)}
	}
	if p.HasField(sgp22.TagProfilePolicyRules) {
		rules := p.ProfilePolicyRules
		m.PolicyRules = &PolicyRules{UpdateControl: rules.UpdateControl, DisablingNotAllowed: rules.DisablingNotAllowed, DeletionNotAllowed: rules.DeletionNotAllowed}
	}
	if p.HasField(sgp22.TagNotificationConfigurationInfo) {
		m.Notifications = make([]NotificationConfig, 0, len(p.NotificationConfigurationInfo))
		for _, entry := range p.NotificationConfigurationInfo {
			cfg := NotificationConfig{Address: entry.Address}
			for _, op := range entry.ProfileManagementOperations {
				cfg.Operations = append(cfg.Operations, notificationOperations[op])
			}
			m.Notifications = append(m.Notifications, cfg)
		}
	}
	if p.HasField(sgp22.TagProfileIconType) {
		switch p.IconType {
		case sgp22.ProfileIconTypeJPG:
			m.IconType = "JPEG"
		case sgp22.ProfileIconTypePNG:
			m.IconType = "PNG"
		default:
			m.IconType = fmt.Sprintf("unknown (%d)", p.IconType)
		}
	}
	if p.HasField(sgp22.TagProfileIcon) {
		m.IconBase64 = new(p.Icon.String())
	}
	if dp := p.SMDPProprietaryData; dp != nil {
		m.SMDPData = &ProprietaryData{OID: dp.OID, AdditionalFields: make([]string, len(dp.AdditionalFields))}
		for i, field := range dp.AdditionalFields {
			m.SMDPData.AdditionalFields[i] = fmt.Sprintf("%X", field)
		}
	}
	if p.HasField(sgp22.TagServiceSpecificData) {
		m.ServiceData = serviceData(p.ServiceSpecificData)
	}
	if p.HasField(sgp22.TagNonStoredServiceSpecificData) {
		m.NonStoredServiceData = serviceData(p.NonStoredServiceSpecificData)
	}
	return m
}

func ProfileFields(p Profile) []InfoField {
	fields := []InfoField{{"ICCID", p.ICCID}, {"State", p.State}, {"Name", p.Name}, {"Nickname", p.Nickname}, {"Provider", p.Provider}, {"Class", p.Class}, {"ISD-P AID", p.ISDPAID}}
	if p.Port != nil {
		fields = append(fields, InfoField{"eSIM port", fmt.Sprint(*p.Port)})
	}
	m := p.Metadata
	if m == nil {
		return fields
	}
	add := func(label, value string) { fields = append(fields, InfoField{label, value}) }
	if owner := m.Owner; owner != nil {
		add("Owner MCC", owner.MCC)
		add("Owner MNC", owner.MNC)
		add("Owner PLMN (hex)", owner.PLMN)
		if owner.GID1 != nil {
			add("GID1 (hex)", *owner.GID1)
		}
		if owner.GID2 != nil {
			add("GID2 (hex)", *owner.GID2)
		}
	}
	if rules := m.PolicyRules; rules != nil {
		flags := []string{}
		if rules.UpdateControl {
			flags = append(flags, "update control")
		}
		if rules.DisablingNotAllowed {
			flags = append(flags, "disabling not allowed")
		}
		if rules.DeletionNotAllowed {
			flags = append(flags, "deletion not allowed")
		}
		value := "none"
		if len(flags) > 0 {
			value = strings.Join(flags, ", ")
		}
		add("Policy rules", value)
	}
	if m.Notifications != nil && len(m.Notifications) == 0 {
		add("Notifications", "none")
	}
	for _, config := range m.Notifications {
		add("Notify on "+strings.Join(config.Operations, ", "), config.Address)
	}
	if m.IconType != "" {
		add("Icon type", m.IconType)
	}
	if dp := m.SMDPData; dp != nil {
		add("SM-DP+ OID", dp.OID)
		for i, field := range dp.AdditionalFields {
			add(fmt.Sprintf("SM-DP+ field %d (hex)", i+1), field)
		}
	}
	addService := func(label string, entries []ServiceData) {
		if entries != nil && len(entries) == 0 {
			add(label, "none")
		}
		for _, data := range entries {
			add(label+" OID", data.OID)
			add(label+" (hex)", data.Data)
		}
	}
	addService("Service data", m.ServiceData)
	addService("Non-stored service data", m.NonStoredServiceData)
	if m.IconBase64 != nil {
		add("Icon (base64)", *m.IconBase64)
	}
	return fields
}
