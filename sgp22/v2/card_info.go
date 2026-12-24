package sgp22

import (
	"bytes"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

// EUICCInfo contains the fields shared by the two GetEuiccInfo responses.
type EUICCInfo struct {
	// ResponseData holds the complete BF20 or BF22 response data, excluding status words.
	ResponseData []byte
	sgp22.CardIdentity
}

type EUICCInfo1 EUICCInfo

type EUICCInfo2 struct {
	EUICCInfo
	sgp22.CardInfo2Fields

	RSPCapabilities sgp22.CapabilityBits
}

func (info *EUICCInfo1) UnmarshalBERTLV(t *bertlv.TLV) error {
	return sgp22.DecodeCardInfoTLV(t, info)
}

func (info *EUICCInfo1) UnmarshalResponseAPDU(data []byte) error {
	t, err := sgp22.ParseCardInfoResponse(data, bertlv.ContextSpecific.Constructed(32))
	if err != nil {
		return err
	}
	if err := info.CardIdentity.UnmarshalBERTLV(t); err != nil {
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
	if err := parsed.CardIdentity.UnmarshalBERTLV(t); err != nil {
		return err
	}
	if err := parsed.CardInfo2Fields.UnmarshalBERTLV(t); err != nil {
		return err
	}
	if err := t.First(bertlv.ContextSpecific.Primitive(8)).UnmarshalValue(&parsed.RSPCapabilities); err != nil {
		return fmt.Errorf("RSP capabilities: %w", err)
	}
	parsed.ResponseData = bytes.Clone(data)
	*info = parsed
	return nil
}
