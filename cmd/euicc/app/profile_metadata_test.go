package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func TestProfileMetadataPreservesReportedFields(t *testing.T) {
	value, children := bertlv.NewValue, bertlv.NewChildren
	tag := bertlv.ContextSpecific.Primitive
	p := new(sgp22v3.ProfileInfo)
	if err := p.UnmarshalBERTLV(children(p.Tag(),
		children(sgp22.TagProfileOwner, value(tag(0), []byte{0x13, 0xf0, 0x62}), value(tag(1), nil)),
		value(sgp22.TagProfilePolicyRules, []byte{0x05, 0}),
		children(sgp22.TagNotificationConfigurationInfo, children(bertlv.Universal.Constructed(16),
			value(tag(0), []byte{0x04, 0x60}), value(tag(1), []byte("example.com")))),
		value(sgp22.TagProfileIconType, []byte{0}),
		value(sgp22.TagProfileIcon, []byte{0xab, 0xcd}),
		children(sgp22.TagServiceSpecificData),
		children(sgp22.TagSMDPProprietaryData, value(tag(0), []byte{42, 3}), value(tag(1), []byte{0xfe})),
	)); err != nil {
		t.Fatal(err)
	}

	profile := profileInfo(&p.ProfileInfo)
	if profile.Metadata != nil {
		t.Fatal("list includes extended metadata")
	}
	profile.Metadata = profileMetadata(&p.ProfileInfo)
	fields := ProfileFields(profile)
	for _, want := range []InfoField{
		{"Owner MCC", "310"}, {"Owner MNC", "26"}, {"Owner PLMN (hex)", "13F062"},
		{"GID1 (hex)", ""}, {"Policy rules", "none"}, {"Notify on enable, disable", "example.com"},
		{"Icon type", "JPEG"}, {"Icon (base64)", "q80="}, {"Service data", "none"},
		{"SM-DP+ OID", "1.2.3"}, {"SM-DP+ field 1 (hex)", "8101FE"},
	} {
		if !slices.Contains(fields, want) {
			t.Errorf("missing %+v in %v", want, fields)
		}
	}
	wire, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"disabling_not_allowed":false`, `"gid1_hex":""`, `"service_specific_data":[]`, `"icon_base64":"q80="`} {
		if !strings.Contains(string(wire), want) {
			t.Errorf("missing %s in %s", want, wire)
		}
	}
	for _, absent := range []string{"gid2_hex", "non_stored_service_specific_data"} {
		if strings.Contains(string(wire), absent) {
			t.Errorf("unexpected %s in %s", absent, wire)
		}
	}
}

func TestProfileFieldOrderAndSections(t *testing.T) {
	p := Profile{
		Port: new(byte(1)),
		Metadata: &ProfileMetadata{
			PolicyRules: &PolicyRules{DeletionNotAllowed: true},
			IconType:    "PNG", IconBase64: new("data"),
		},
	}
	labels := func(fields []InfoField) []string {
		var result []string
		for _, field := range fields {
			result = append(result, field.Label)
		}
		return result
	}
	want := []string{"ICCID", "State", "Name", "Nickname", "Provider", "Class", "ISD-P AID", "eSIM port", "Policy rules", "Icon type", "Icon (base64)"}
	if got := labels(ProfileFields(p)); !slices.Equal(got, want) {
		t.Fatalf("flat field order: %v", got)
	}
	groups := GroupProfileFields(p)
	if got := labels(groups[RawFields]); !slices.Equal(got, []string{"ISD-P AID", "Icon (base64)"}) {
		t.Fatalf("raw fields: %v", got)
	}
	if got := groups[PolicyFields]; !slices.Equal(got, []InfoField{{"Policy rules", "deletion not allowed"}}) {
		t.Fatalf("policy fields: %v", got)
	}
}
