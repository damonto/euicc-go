package sgp22

import (
	"bytes"
	"errors"
	"unicode/utf8"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

// EuiccConfiguredAddressesRequest is a request to get the default SM-DP+ address and the root SM-DS address.
//
// See SGP.22 v3.1 §5.7.3, ES10a.GetEuiccConfiguredData.
type EuiccConfiguredAddressesRequest struct {
	sgp22.EuiccConfiguredAddressesRequest
}

func (r *EuiccConfiguredAddressesRequest) CardResponse() *EuiccConfiguredAddressesResponse {
	return new(EuiccConfiguredAddressesResponse)
}

type EuiccConfiguredAddressesResponse struct {
	sgp22.ConfiguredAddresses
}

func (*EuiccConfiguredAddressesResponse) Valid() error { return nil }

func (r *EuiccConfiguredAddressesResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	var addresses sgp22.EuiccConfiguredAddressesResponse
	if err := addresses.UnmarshalBERTLV(tlv); err != nil {
		return err
	}
	var response EuiccConfiguredAddressesResponse
	response.DefaultSMDPAddress = addresses.DefaultSMDPAddress
	response.RootSMDSAddress = addresses.RootSMDSAddress
	if addresses := tlv.First(bertlv.ContextSpecific.Constructed(2)); addresses != nil {
		for _, addr := range addresses.Children {
			if addr == nil || !addr.Tag.Equal(bertlv.Universal.Primitive(12)) || !utf8.Valid(addr.Value) {
				return sgp22.ErrUnexpectedTag
			}
			response.AdditionalRootSMDSAddresses = append(response.AdditionalRootSMDSAddresses, string(addr.Value))
		}
	}
	if ci := tlv.First(bertlv.ContextSpecific.Primitive(3)); ci != nil {
		if len(ci.Value) != 20 || len(tlv.Find(ci.Tag)) != 1 {
			return errors.New("invalid allowed CI key identifier")
		}
		response.AllowedCIPKID = bytes.Clone(ci.Value)
	}
	if list := tlv.First(bertlv.ContextSpecific.Constructed(4)); list != nil {
		for _, entry := range list.Children {
			if entry == nil || !entry.Tag.Equal(bertlv.Universal.Constructed(16)) {
				return sgp22.ErrUnexpectedTag
			}
			key := entry.First(bertlv.ContextSpecific.Primitive(0))
			name := entry.First(bertlv.ContextSpecific.Primitive(1))
			if key == nil || len(key.Value) != 20 || name == nil || !utf8.Valid(name.Value) {
				return sgp22.ErrUnexpectedTag
			}
			response.CIList = append(response.CIList, sgp22.ConfiguredCI{KeyID: bytes.Clone(key.Value), Name: string(name.Value)})
		}
	}
	*r = response
	return nil
}

// SetDefaultDPAddressRequest is a request to set the default SM-DP+ address.
//
// See SGP.22 v3.1 §5.7.4, ES10a.SetDefaultDpAddress.
type SetDefaultDPAddressRequest struct {
	DefaultDPAddress string
	AllowedCIPKID    []byte
}

func (r *SetDefaultDPAddressRequest) CardResponse() *SetDefaultDPAddressResponse {
	return new(SetDefaultDPAddressResponse)
}

func (r *SetDefaultDPAddressRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	base := sgp22.SetDefaultDPAddressRequest{DefaultDPAddress: r.DefaultDPAddress}
	request, err := base.MarshalBERTLV()
	if err != nil {
		return nil, err
	}
	if r.AllowedCIPKID != nil {
		if len(r.AllowedCIPKID) != 20 {
			return nil, errors.New("allowed CI key identifier must contain 20 bytes")
		}
		request.Children = append(request.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), r.AllowedCIPKID))
	}
	return request, nil
}

type SetDefaultDPAddressResponse struct {
	sgp22.SetDefaultDPAddressResponse
}

func (r *SetDefaultDPAddressResponse) Valid() error {
	if r != nil && r.Result == sgp22.SetDefaultDPAddressResultOK {
		return nil
	}
	if r != nil && r.Result == 8 {
		return errors.New("eUICC does not support the specified CI key")
	}
	return sgp22.ErrUndefined
}

func (*SetDefaultDPAddressRequest) Tag() bertlv.Tag { return []byte{0xBF, 0x3F} }
