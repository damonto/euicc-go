package sgp22

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
)

// EuiccRspCapability bit positions defined in SGP.22 §4.3.
const (
	RSPEnterpriseProfiles     = 9
	RSPDeviceChange           = 11
	RSPCRLStapling            = 15
	RSPCertificateChain       = 16
	RSPSignedSMDSResponse     = 17
	RSPCapabilitiesInInfo1    = 18
	RSPCancelForEmptyNames    = 20
	RSPCommonAuthenticationV3 = 23
)

type EUICCInfo = sgp22.EUICCInfo

type EUICCInfo1 EUICCInfo

type EUICCInfo2 sgp22.EUICCInfo2

func unmarshalCardIdentity(t *bertlv.TLV, info *EUICCInfo) error {
	var parsed EUICCInfo
	var identity sgp22.CardIdentity
	if err := identity.UnmarshalBERTLV(t); err != nil {
		return err
	}
	parsed.LowestSVN = identity.SVN
	parsed.VerificationKeyIDs = identity.VerificationKeyIDs
	parsed.SigningKeyIDs = identity.SigningKeyIDs
	var err error
	if field := t.First(bertlv.ContextSpecific.Primitive(19)); field != nil {
		parsed.HighestSVN = new(sgp22.Version)
		if err := field.UnmarshalValue(parsed.HighestSVN); err != nil {
			return fmt.Errorf("highest SVN: %w", err)
		}
	}
	if field := t.First(bertlv.ContextSpecific.Constructed(17)); field != nil {
		if parsed.SigningKeyIDsV3, err = sgp22.DecodeCIKeyIDs(field); err != nil {
			return fmt.Errorf("v3 signing keys: %w", err)
		}
	}
	capabilities := t.Find(bertlv.ContextSpecific.Primitive(8))
	if len(capabilities) > 1 || t.First(bertlv.ContextSpecific.Constructed(8)) != nil {
		return errors.New("invalid eUICC RSP capability field")
	}
	if len(capabilities) == 1 {
		field := capabilities[0]
		if err := field.UnmarshalValue(&parsed.RSPCapabilities); err != nil {
			return fmt.Errorf("RSP capabilities: %w", err)
		}
	}
	*info = parsed
	return nil
}

func (info *EUICCInfo1) UnmarshalBERTLV(t *bertlv.TLV) error {
	return sgp22.DecodeCardInfoTLV(t, info)
}

func (info *EUICCInfo1) UnmarshalResponseAPDU(data []byte) error {
	t, err := sgp22.ParseCardInfoResponse(data, bertlv.ContextSpecific.Constructed(32))
	if err != nil {
		return err
	}
	if err := unmarshalCardIdentity(t, (*EUICCInfo)(info)); err != nil {
		return err
	}
	info.ResponseData = bytes.Clone(data)
	return nil
}

func (info *EUICCInfo2) UnmarshalBERTLV(t *bertlv.TLV) error {
	return sgp22.DecodeCardInfoTLV(t, info)
}

func (info *EUICCInfo2) UnmarshalResponseAPDU(data []byte) error {
	t, err := sgp22.ParseCardInfoResponse(data, bertlv.ContextSpecific.Constructed(34))
	if err != nil {
		return err
	}
	var parsed EUICCInfo2
	if err := unmarshalCardIdentity(t, &parsed.EUICCInfo); err != nil {
		return err
	}
	if parsed.RSPCapabilities == nil {
		return errors.New("missing EUICCInfo2 RSP capabilities")
	}
	if err := parsed.CardInfo2Fields.UnmarshalBERTLV(t); err != nil {
		return err
	}

	if f := t.First(bertlv.ContextSpecific.Primitive(16)); f != nil {
		mode := new(int)
		if err := f.UnmarshalValue(primitive.UnmarshalInt(mode)); err != nil {
			return err
		}
		parsed.LPAMode = mode
	}
	if f := t.First(bertlv.ContextSpecific.Primitive(18)); f != nil {
		if len(f.Value) > 32 {
			return errors.New("additional eUICC info exceeds 32 bytes")
		}
		parsed.AdditionalEUICCInfo = bytes.Clone(f.Value)
	}
	parsed.ResponseData = bytes.Clone(data)
	*info = parsed
	return nil
}
