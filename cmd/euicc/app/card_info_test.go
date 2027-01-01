package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/lpa"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func TestCardPlatformFields(t *testing.T) {
	caps := make(sgp22.CapabilityBits, 32)
	caps[sgp22.UICCJavaCard], caps[31] = true, true
	card := CardInfo{CardPlatform: cardPlatform(&sgp22.EUICCInfo2{
		EUICCInfo: sgp22.EUICCInfo{LowestSVN: sgp22.Version{Major: 2, Minor: 1}, HighestSVN: &sgp22.Version{Major: 3, Minor: 1}, SigningKeyIDsV3: [][]byte{{0x80}}, ResponseData: []byte{0xbf, 0x22}, VerificationKeyIDs: [][]byte{{0xfe}, {0x01}}},
		LPAMode:   new(0), CardInfo2Fields: sgp22.CardInfo2Fields{UICCCapabilities: caps, Category: new(sgp22.CardOther),
			ForbiddenPolicyRules: &sgp22.ProfilePolicyRules{}, Certification: &sgp22.CertificationData{PlatformLabel: "Example"}},
	})}
	for _, want := range []InfoField{
		{"Free nonvolatile memory", "0 KiB"}, {"Free volatile memory", "0 KiB"},
		{"UICC capabilities", "Java Card, bit 31"}, {"CI verification key IDs", "FE, 01"},
		{"Card category", "other"}, {"Forbidden policy rules", "none"}, {"Certification platform label", "Example"},
		{"EUICCInfo2 response (hex)", "BF22"}, {"Active LPA", "LPAd"}, {"Highest SVN", "3.1.0"}, {"Lowest SVN", "2.1.0"}, {"V3 CI signing key IDs", "80"},
	} {
		if !slices.Contains(CardFields(card), want) {
			t.Errorf("missing %+v", want)
		}
	}
	data, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"free_volatile_bytes":0`, `"forbidden_policy_rules":[]`, `"firmware_version":"0.0.0"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s: %s", want, data)
		}
	}
	if strings.Contains(string(data), "tre_properties") {
		t.Fatalf("absent TRE properties: %s", data)
	}
}

func TestFormatStorageSize(t *testing.T) {
	for _, tc := range []struct {
		bytes uint64
		want  string
	}{
		{0, "0 KiB"},
		{512, "0.5 KiB"},
		{1024, "1 KiB"},
		{1536, "1.5 KiB"},
		{1023 << 10, "1023 KiB"},
		{1 << 20, "1 MiB"},
		{1 << 30, "1 GiB"},
	} {
		if got := FormatStorageSize(tc.bytes); got != tc.want {
			t.Errorf("FormatStorageSize(%d) = %q, want %q", tc.bytes, got, tc.want)
		}
	}
}

type partialInfoCard struct{ sgp22.Transmitter }

func (partialInfoCard) Transmit(ctx context.Context, request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	if _, ok := request.(*sgp22v3.EuiccConfiguredAddressesRequest); !ok {
		return errors.New("unsupported")
	}
	return response.UnmarshalBERTLV(bertlv.NewChildren(bertlv.ContextSpecific.Constructed(60),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), []byte("root.example"))))
}

func TestCardInfoPartialResponse(t *testing.T) {
	s := &cardSession{client: &lpa.Client{APDU: partialInfoCard{}}}
	info, err := s.CardInfo(t.Context())
	if err == nil || len(info.ReadErrors) != 3 || info.Addresses == nil || info.Addresses.RootSMDS != "root.example" {
		t.Fatalf("%+v: %v", info, err)
	}
	data, err := json.Marshal(info)
	if err != nil || strings.Contains(string(data), "free_volatile_bytes") {
		t.Fatalf("partial card JSON: %s %v", data, err)
	}
}
