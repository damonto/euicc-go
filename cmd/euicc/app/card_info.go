package app

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"

	sgp22 "github.com/damonto/euicc-go/v2"
)

// FormatStorageSize formats a byte count for display, starting at KiB.
func FormatStorageSize(bytes uint64) string {
	unitSize := uint64(1024)
	unit := "KiB"
	for _, next := range []string{"MiB", "GiB", "TiB", "PiB", "EiB"} {
		if bytes/unitSize < 1024 {
			break
		}
		unitSize *= 1024
		unit = next
	}
	value := strconv.FormatFloat(float64(bytes)/float64(unitSize), 'f', 3, 64)
	return strings.TrimSuffix(strings.TrimRight(value, "0"), ".") + " " + unit
}

// CardPlatform is embedded so the original card info JSON fields keep their names.
// When EUICCInfo2 fails the entire group is absent, including its memory counters.
type CardInfo struct {
	EID string `json:"eid,omitempty"`
	*CardPlatform
	Addresses  *CardAddresses `json:"configured_addresses,omitempty"`
	Info1      *CardIdentity  `json:"euicc_info1,omitempty"`
	ReadErrors []string       `json:"read_errors,omitempty"`
}

type CardAddresses struct {
	DefaultSMDP string `json:"default_smdp_address"`
	RootSMDS    string `json:"root_smds_address"`
}

type CardIdentity struct {
	RSPVersion         string   `json:"rsp_version"`
	VerificationKeyIDs []string `json:"verification_key_ids"`
	SigningKeyIDs      []string `json:"signing_key_ids"`
	ResponseHex        string   `json:"response_hex"`
}

type CardPlatform struct {
	CardIdentity
	FirmwareVersion           string             `json:"firmware_version"`
	ProfileVersion            string             `json:"profile_version"`
	ProtectionProfileVersion  string             `json:"protection_profile_version"`
	AdditionalProfileVersions []string           `json:"additional_profile_versions,omitzero"`
	TS102241Version           string             `json:"ts_102_241_version,omitempty"`
	GlobalPlatformVersion     string             `json:"global_platform_version,omitempty"`
	InstalledApplications     uint64             `json:"installed_applications"`
	FreeNonVolatileBytes      uint64             `json:"free_non_volatile_bytes"`
	FreeVolatileBytes         uint64             `json:"free_volatile_bytes"`
	UICCCapabilities          []string           `json:"uicc_capabilities"`
	RSPCapabilities           []string           `json:"rsp_capabilities"`
	Category                  string             `json:"category,omitempty"`
	ForbiddenPolicyRules      []string           `json:"forbidden_policy_rules,omitzero"`
	SASAccreditationNumber    string             `json:"sas_accreditation_number"`
	Certification             *CardCertification `json:"certification,omitempty"`
	TREProperties             []string           `json:"tre_properties,omitzero"`
	TREProductReference       *string            `json:"tre_product_reference,omitempty"`
}

type CardCertification struct {
	PlatformLabel    string `json:"platform_label"`
	DiscoveryBaseURL string `json:"discovery_base_url"`
}

// Positions correspond to the UICC, RSP and TRE bit positions in sgp22.CapabilityBits.
var uiccCapabilities = []string{
	"Contactless", "USIM", "ISIM", "CSIM", "AKA Milenage", "AKA CAVE", "AKA TUAK 128", "AKA TUAK 256",
	"USIM test algorithm", "", "GBA authentication (USIM)", "GBA authentication (ISIM)", "MBMS authentication (USIM)", "EAP client",
	"Java Card", "MULTOS", "Multiple USIM", "Multiple ISIM", "Multiple CSIM", "BER-TLV files", "DF link", "CAT-TP",
	"Get Identity", "Profile A (X25519)", "Profile B (P-256)", "SUCI calculator API", "DNS resolution", "SCP11ac", "SCP11c authorization", "S16 mode",
}
var rspCapabilities = []string{"Additional profile", "CRL support", "Remote profile management", "Test profile support", "Device info extensibility", "Service-specific data"}
var treProperties = []string{"Discrete", "Integrated", "Remote memory"}

func capabilityNames(bits sgp22.CapabilityBits, names []string) []string {
	out := make([]string, 0)
	for bit, set := range bits {
		if !set {
			continue
		}
		if bit < len(names) && names[bit] != "" {
			out = append(out, names[bit])
		} else {
			out = append(out, fmt.Sprintf("bit %d", bit))
		}
	}
	return out
}

func cardIdentity(info sgp22.EUICCInfo) CardIdentity {
	hexIDs := func(ids [][]byte) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = fmt.Sprintf("%X", id)
		}
		return out
	}
	return CardIdentity{
		RSPVersion: info.SVN.String(), VerificationKeyIDs: hexIDs(info.VerificationKeyIDs),
		SigningKeyIDs: hexIDs(info.SigningKeyIDs), ResponseHex: fmt.Sprintf("%X", info.ResponseData),
	}
}

func cardPlatform(info *sgp22.EUICCInfo2) *CardPlatform {
	p := &CardPlatform{
		CardIdentity: cardIdentity(info.EUICCInfo), FirmwareVersion: info.FirmwareVersion.String(),
		ProfileVersion: info.ProfileVersion.String(), ProtectionProfileVersion: info.ProtectionProfileVersion.String(),
		InstalledApplications: info.Resources.InstalledApplications,
		FreeNonVolatileBytes:  info.Resources.FreeNonVolatileBytes, FreeVolatileBytes: info.Resources.FreeVolatileBytes,
		UICCCapabilities: capabilityNames(info.UICCCapabilities, uiccCapabilities), RSPCapabilities: capabilityNames(info.RSPCapabilities, rspCapabilities),
		SASAccreditationNumber: info.SASAccreditationNumber, TREProductReference: info.TREProductReference,
	}
	if info.AdditionalProfileVersions != nil {
		p.AdditionalProfileVersions = make([]string, len(info.AdditionalProfileVersions))
		for i, v := range info.AdditionalProfileVersions {
			p.AdditionalProfileVersions[i] = v.String()
		}
	}
	if info.GlobalPlatformVersion != nil {
		p.GlobalPlatformVersion = info.GlobalPlatformVersion.String()
	}
	if info.TS102241Version != nil {
		p.TS102241Version = info.TS102241Version.String()
	}
	if info.Category != nil {
		categories := [...]string{"other", "basic", "medium", "contactless"}
		c := *info.Category
		if c >= 0 && int(c) < len(categories) {
			p.Category = categories[c]
		} else {
			p.Category = fmt.Sprintf("unknown (%d)", c)
		}
	}
	if rules := info.ForbiddenPolicyRules; rules != nil {
		p.ForbiddenPolicyRules = []string{}
		if rules.UpdateControl {
			p.ForbiddenPolicyRules = append(p.ForbiddenPolicyRules, "update control")
		}
		if rules.DisablingNotAllowed {
			p.ForbiddenPolicyRules = append(p.ForbiddenPolicyRules, "disabling not allowed")
		}
		if rules.DeletionNotAllowed {
			p.ForbiddenPolicyRules = append(p.ForbiddenPolicyRules, "deletion not allowed")
		}
	}
	if c := info.Certification; c != nil {
		p.Certification = &CardCertification{c.PlatformLabel, c.DiscoveryBaseURL}
	}
	if info.TREProperties != nil {
		p.TREProperties = capabilityNames(info.TREProperties, treProperties)
	}
	return p
}

func (s *cardSession) CardInfo() (CardInfo, error) {
	var card CardInfo
	var failures []error
	record := func(label string, err error) {
		problem := fmt.Errorf("%s: %w", label, err)
		failures = append(failures, problem)
		card.ReadErrors = append(card.ReadErrors, problem.Error())
	}
	if eid, err := s.EID(); err != nil {
		record("EID", err)
	} else {
		card.EID = eid
	}
	if info, err := s.client.EUICCInfo2(); err != nil {
		record("EUICCInfo2", err)
	} else {
		card.CardPlatform = cardPlatform(info)
	}
	if a, err := s.client.EUICCConfiguredAddresses(); err != nil {
		record("configured addresses", err)
	} else {
		card.Addresses = &CardAddresses{a.DefaultSMDPAddress, a.RootSMDSAddress}
	}
	if i, err := s.client.EUICCInfo1(); err != nil {
		record("EUICCInfo1", err)
	} else {
		id := cardIdentity(sgp22.EUICCInfo(*i))
		card.Info1 = &id
	}
	return card, errors.Join(failures...)
}

func CardFields(card CardInfo) []InfoField {
	var fields []InfoField
	add := func(label, value string) { fields = append(fields, InfoField{label, value}) }
	list := func(label string, items []string) {
		if items == nil {
			return
		}
		if len(items) == 0 {
			add(label, "none")
			return
		}
		add(label, strings.Join(items, ", "))
	}
	if card.EID != "" {
		add("EID", card.EID)
	}
	if a := card.Addresses; a != nil {
		add("Default SM-DP+", cmp.Or(a.DefaultSMDP, "not configured"))
		add("Root SM-DS", a.RootSMDS)
	}
	if p := card.CardPlatform; p != nil {
		add("Firmware", p.FirmwareVersion)
		add("RSP version", p.RSPVersion)
		add("Free nonvolatile memory", FormatStorageSize(p.FreeNonVolatileBytes))
		add("Free volatile memory", FormatStorageSize(p.FreeVolatileBytes))
		add("Installed applications (wire value)", strconv.FormatUint(p.InstalledApplications, 10))
		add("Profile version", p.ProfileVersion)
		add("Protection profile version", p.ProtectionProfileVersion)
		list("Additional profile versions", p.AdditionalProfileVersions)
		if p.TS102241Version != "" {
			add("TS 102 241 version", p.TS102241Version)
		}
		if p.GlobalPlatformVersion != "" {
			add("GlobalPlatform version", p.GlobalPlatformVersion)
		}
		if p.Category != "" {
			add("Card category", p.Category)
		}
		list("UICC capabilities", p.UICCCapabilities)
		list("RSP capabilities", p.RSPCapabilities)
		list("Forbidden policy rules", p.ForbiddenPolicyRules)
		add("SAS accreditation number", p.SASAccreditationNumber)
		if c := p.Certification; c != nil {
			add("Certification platform label", c.PlatformLabel)
			add("Certification discovery URL", c.DiscoveryBaseURL)
		}
		list("TRE properties", p.TREProperties)
		if p.TREProductReference != nil {
			add("TRE product reference", *p.TREProductReference)
		}
		list("CI verification key IDs", p.VerificationKeyIDs)
		list("CI signing key IDs", p.SigningKeyIDs)
	}
	if i := card.Info1; i != nil {
		add("EUICCInfo1 RSP version", i.RSPVersion)
		list("EUICCInfo1 verification key IDs", i.VerificationKeyIDs)
		list("EUICCInfo1 signing key IDs", i.SigningKeyIDs)
	}
	for _, e := range card.ReadErrors {
		add("Read error", e)
	}
	if card.Info1 != nil {
		add("EUICCInfo1 response (hex)", card.Info1.ResponseHex)
	}
	if card.CardPlatform != nil {
		add("EUICCInfo2 response (hex)", card.ResponseHex)
	}
	return fields
}
