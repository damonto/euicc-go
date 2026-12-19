package sgp22

import (
	"bytes"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
)

// Version contains the three binary version components defined in SGP.22.
type Version struct{ Major, Minor, Revision byte }

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Revision) }

func (v *Version) UnmarshalBinary(data []byte) error {
	if len(data) != 3 {
		return errors.New("expected a three-byte version")
	}
	*v = Version{Major: data[0], Minor: data[1], Revision: data[2]}
	return nil
}

// EUICCInfo contains the fields shared by the two GetEuiccInfo responses.
type EUICCInfo struct {
	// ResponseData holds the complete BF20 or BF22 response data, excluding status words.
	ResponseData       []byte
	SVN                Version
	VerificationKeyIDs [][]byte
	SigningKeyIDs      [][]byte
}

type EUICCInfo1 EUICCInfo

type CardResources struct {
	// SGP.22 sets this wire value to zero even when profiles are installed.
	InstalledApplications uint64
	FreeNonVolatileBytes  uint64
	FreeVolatileBytes     uint64
}

type CardCategory int

const (
	CardOther CardCategory = iota
	CardBasic
	CardMedium
	CardContactless
)

type CertificationData struct{ PlatformLabel, DiscoveryBaseURL string }

func (c *CertificationData) UnmarshalBERTLV(t *bertlv.TLV) error {
	if t == nil || !t.Tag.Equal(bertlv.ContextSpecific.Constructed(12)) {
		return ErrUnexpectedTag
	}
	label, err := infoString(t.First(bertlv.ContextSpecific.Primitive(0)))
	if err != nil {
		return err
	}
	url, err := infoString(t.First(bertlv.ContextSpecific.Primitive(1)))
	if err != nil {
		return err
	}
	*c = CertificationData{PlatformLabel: label, DiscoveryBaseURL: url}
	return nil
}

// CapabilityBits preserves the numbered capability bits, including future additions.
type CapabilityBits []bool

func (b CapabilityBits) Has(bit int) bool { return bit >= 0 && bit < len(b) && b[bit] }

func (b *CapabilityBits) UnmarshalBinary(data []byte) error {
	return primitive.UnmarshalBitString((*[]bool)(b)).UnmarshalBinary(data)
}

// UICC capability bit positions from TCA Profile Package v3.2, PEDefinitions.
const (
	UICCContactless = iota
	UICCUSIM
	UICCISIM
	UICCCSIM
	UICCAKAMilenage
	UICCAKACAVE
	UICCAKATUAK128
	UICCAKATUAK256
	UICCUSIMTestAlgorithm
	_ // Reserved for further algorithms.
	UICCGBAAuthUSIM
	UICCGBAAuthISIM
	UICCMBMSAuthUSIM
	UICCEAPClient
	UICCJavaCard
	UICCMultos
	UICCMultipleUSIM
	UICCMultipleISIM
	UICCMultipleCSIM
	UICCBERTLVFiles
	UICCDFLink
	UICCCATTP
	UICCGetIdentity
	UICCProfileAX25519
	UICCProfileBP256
	UICCSUCICalculatorAPI
	UICCDNSResolution
	UICCSCP11AC
	UICCSCP11CAuthorization
	UICCS16Mode
)

const (
	RSPAdditionalProfile = iota
	RSPCRLSupport
	RSPRemoteProfileManagement
	RSPTestProfileSupport
	RSPDeviceInfoExtensibility
	RSPServiceSpecificData
)

const (
	TREDiscrete = iota
	TREIntegrated
	TRERemoteMemory
)

type EUICCInfo2 struct {
	EUICCInfo
	ProfileVersion            Version
	FirmwareVersion           Version
	ProtectionProfileVersion  Version
	AdditionalProfileVersions []Version
	TS102241Version           *Version
	GlobalPlatformVersion     *Version
	Resources                 CardResources
	UICCCapabilities          CapabilityBits
	RSPCapabilities           CapabilityBits
	Category                  *CardCategory
	ForbiddenPolicyRules      *ProfilePolicyRules
	SASAccreditationNumber    string
	Certification             *CertificationData
	TREProperties             CapabilityBits
	TREProductReference       *string
}

func keyIDs(field *bertlv.TLV) ([][]byte, error) {
	if field == nil {
		return nil, errors.New("missing CI key list")
	}
	ids := make([][]byte, 0, len(field.Children))
	for _, key := range field.Children {
		if key == nil || !key.Tag.Equal(bertlv.Universal.Primitive(4)) || len(key.Value) == 0 {
			return nil, errors.New("invalid CI key identifier")
		}
		ids = append(ids, bytes.Clone(key.Value))
	}
	return ids, nil
}

func (info *EUICCInfo) unmarshalFields(t *bertlv.TLV) error {
	var parsed EUICCInfo
	if err := t.First(bertlv.ContextSpecific.Primitive(2)).UnmarshalValue(&parsed.SVN); err != nil {
		return fmt.Errorf("svn: %w", err)
	}
	var err error
	if parsed.VerificationKeyIDs, err = keyIDs(t.First(bertlv.ContextSpecific.Constructed(9))); err != nil {
		return fmt.Errorf("verification keys: %w", err)
	}
	if parsed.SigningKeyIDs, err = keyIDs(t.First(bertlv.ContextSpecific.Constructed(10))); err != nil {
		return fmt.Errorf("signing keys: %w", err)
	}
	*info = parsed
	return nil
}

// unmarshalCardInfoTLV supports transports that supply an already decoded TLV.
func unmarshalCardInfoTLV(t *bertlv.TLV, dest ResponseAPDUUnmarshaler) error {
	if t == nil {
		return ErrUnexpectedTag
	}
	data, err := t.Bytes()
	if err != nil {
		return err
	}
	return dest.UnmarshalResponseAPDU(data)
}

func (info *EUICCInfo1) UnmarshalBERTLV(t *bertlv.TLV) error {
	return unmarshalCardInfoTLV(t, info)
}

func (info *EUICCInfo1) UnmarshalResponseAPDU(data []byte) error {
	var t bertlv.TLV
	if err := t.UnmarshalBinary(data); err != nil {
		return err
	}
	if !t.Tag.Equal(bertlv.ContextSpecific.Constructed(32)) {
		return ErrUnexpectedTag
	}
	if err := (*EUICCInfo)(info).unmarshalFields(&t); err != nil {
		return err
	}
	info.ResponseData = bytes.Clone(data)
	return nil
}

// UnmarshalBinary reads the contents of extCardResource (ETSI TS 102 226 §8.2.1.7.2).
func (r *CardResources) UnmarshalBinary(data []byte) error {
	var parsed CardResources
	reader := bytes.NewReader(data)
	for i, dst := range []*uint64{&parsed.InstalledApplications, &parsed.FreeNonVolatileBytes, &parsed.FreeVolatileBytes} {
		var item bertlv.TLV
		if _, err := item.ReadFrom(reader); err != nil {
			return fmt.Errorf("card resource %d: %w", i+1, err)
		}
		if !item.Tag.Equal(bertlv.ContextSpecific.Primitive(uint64(i+1))) || len(item.Value) == 0 {
			return errors.New("invalid card resource field")
		}
		digits := bytes.TrimLeft(item.Value, "\x00")
		if len(digits) > 8 {
			return errors.New("card resource exceeds 64 bits")
		}
		for _, b := range digits {
			*dst = (*dst << 8) | uint64(b)
		}
	}
	if reader.Len() != 0 {
		return errors.New("trailing card resource data")
	}
	*r = parsed
	return nil
}

func infoString(field *bertlv.TLV) (string, error) {
	if field == nil || !utf8.Valid(field.Value) {
		return "", errors.New("missing or invalid UTF-8 field")
	}
	return string(field.Value), nil
}

func (info *EUICCInfo2) UnmarshalBERTLV(t *bertlv.TLV) error {
	return unmarshalCardInfoTLV(t, info)
}

func (info *EUICCInfo2) UnmarshalResponseAPDU(data []byte) error {
	var t bertlv.TLV
	if err := t.UnmarshalBinary(data); err != nil {
		return err
	}
	if !t.Tag.Equal(bertlv.ContextSpecific.Constructed(34)) {
		return ErrUnexpectedTag
	}
	var parsed EUICCInfo2
	if err := parsed.EUICCInfo.unmarshalFields(&t); err != nil {
		return err
	}
	field := func(tag uint64) *bertlv.TLV { return t.First(bertlv.ContextSpecific.Primitive(tag)) }
	if err := field(1).UnmarshalValue(&parsed.ProfileVersion); err != nil {
		return fmt.Errorf("profile version: %w", err)
	}
	if err := field(3).UnmarshalValue(&parsed.FirmwareVersion); err != nil {
		return fmt.Errorf("firmware version: %w", err)
	}
	if err := t.First(bertlv.Universal.Primitive(4)).UnmarshalValue(&parsed.ProtectionProfileVersion); err != nil {
		return fmt.Errorf("protection profile version: %w", err)
	}
	if err := field(4).UnmarshalValue(&parsed.Resources); err != nil {
		return fmt.Errorf("extCardResource: %w", err)
	}
	if err := field(5).UnmarshalValue(&parsed.UICCCapabilities); err != nil {
		return fmt.Errorf("UICC capabilities: %w", err)
	}
	if err := field(8).UnmarshalValue(&parsed.RSPCapabilities); err != nil {
		return fmt.Errorf("RSP capabilities: %w", err)
	}
	var err error
	if parsed.SASAccreditationNumber, err = infoString(t.First(bertlv.Universal.Primitive(12))); err != nil {
		return fmt.Errorf("SAS accreditation: %w", err)
	}
	if err := parsed.unmarshalOptionalFields(&t); err != nil {
		return err
	}
	parsed.ResponseData = bytes.Clone(data)
	*info = parsed
	return nil
}

func (info *EUICCInfo2) unmarshalOptionalFields(t *bertlv.TLV) error {
	for _, item := range []struct {
		tag uint64
		dst **Version
	}{{6, &info.TS102241Version}, {7, &info.GlobalPlatformVersion}} {
		if f := t.First(bertlv.ContextSpecific.Primitive(item.tag)); f != nil {
			var v Version
			if err := f.UnmarshalValue(&v); err != nil {
				return err
			}
			*item.dst = &v
		}
	}
	if f := t.First(bertlv.ContextSpecific.Primitive(11)); f != nil {
		var c CardCategory
		if err := f.UnmarshalValue(primitive.UnmarshalInt(&c)); err != nil {
			return err
		}
		info.Category = &c
	}
	if f := t.First(bertlv.ContextSpecific.Primitive(25)); f != nil {
		var rules ProfilePolicyRules
		if err := f.UnmarshalValue(&rules); err != nil {
			return err
		}
		info.ForbiddenPolicyRules = &rules
	}
	if f := t.First(bertlv.ContextSpecific.Constructed(12)); f != nil {
		var certification CertificationData
		if err := certification.UnmarshalBERTLV(f); err != nil {
			return err
		}
		info.Certification = &certification
	}
	if f := t.First(bertlv.ContextSpecific.Primitive(13)); f != nil {
		if err := f.UnmarshalValue(&info.TREProperties); err != nil {
			return err
		}
	}
	if f := t.First(bertlv.ContextSpecific.Primitive(14)); f != nil {
		ref, err := infoString(f)
		if err != nil {
			return err
		}
		info.TREProductReference = &ref
	}
	if f := t.First(bertlv.ContextSpecific.Constructed(15)); f != nil {
		info.AdditionalProfileVersions = make([]Version, 0, len(f.Children))
		for _, item := range f.Children {
			if item == nil || !item.Tag.Equal(bertlv.Universal.Primitive(4)) {
				return ErrUnexpectedTag
			}
			var v Version
			if err := item.UnmarshalValue(&v); err != nil {
				return err
			}
			info.AdditionalProfileVersions = append(info.AdditionalProfileVersions, v)
		}
	}
	return nil
}
