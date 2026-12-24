package sgp22

import (
	"errors"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

type (
	ProfileInfoListRequest  = sgp22.ProfileInfoListRequest[ProfileInfo, *ProfileInfo]
	ProfileInfoListResponse = sgp22.ProfileInfoListResponse[ProfileInfo, *ProfileInfo]
)

// ProfileOperationRequest is a request to enable, disable, or delete a profile.
//
// See SGP.22 v3.1 §5.7.16, ES10c.EnableProfile.
//
// See SGP.22 v3.1 §5.7.17, ES10c.DisableProfile.
//
// See SGP.22 v3.1 §5.7.18, ES10c.DeleteProfile.
type ProfileOperationRequest struct {
	TargetPort *byte
	Operation  sgp22.ProfileOperation
	Identifier *bertlv.TLV
	Refresh    bool
}

func (r *ProfileOperationRequest) CardResponse() *ProfileOperationResponse {
	return &ProfileOperationResponse{
		ProfileOperationResponse: sgp22.ProfileOperationResponse{Operation: r.Operation},
	}
}

type ProfileOperationResponse struct {
	TargetPort *byte
	sgp22.ProfileOperationResponse
}

func (r *ProfileOperationRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	base := sgp22.ProfileOperationRequest{Operation: r.Operation, Identifier: r.Identifier, Refresh: r.Refresh}
	request, err := base.MarshalBERTLV()
	if err != nil {
		return nil, err
	}
	if r.TargetPort != nil {
		if r.Operation != sgp22.EnableProfile || *r.TargetPort == 0 || *r.TargetPort > 31 {
			return nil, errors.New("invalid target port")
		}
		request.Children = append(request.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(2), []byte{*r.TargetPort}))
	}
	return request, nil
}

func (r *ProfileOperationResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	base := sgp22.ProfileOperationResponse{Operation: r.Operation}
	if err := base.UnmarshalBERTLV(tlv); err != nil {
		return err
	}
	var port *byte
	ports := tlv.Find(bertlv.ContextSpecific.Primitive(1))
	if len(ports) > 1 {
		return sgp22.ErrUnexpectedTag
	}
	if len(ports) == 1 {
		f := ports[0]
		if r.Operation != sgp22.EnableProfile || base.Result != sgp22.ProfileOperationResultOK || len(f.Value) != 1 || f.Value[0] == 0 || f.Value[0] > 31 {
			return sgp22.ErrUnexpectedTag
		}
		port = new(f.Value[0])
	}
	r.TargetPort, r.ProfileOperationResponse = port, base
	return nil
}

func (r *ProfileOperationResponse) Valid() error {
	switch r.Result {
	case sgp22.ProfileOperationResultCommandError:
	case sgp22.ProfileOperationResultDisallowedInTestMode:
		if r.Operation != sgp22.DeleteProfile {
			return r.ProfileOperationResponse.Valid()
		}
	case sgp22.ProfileOperationResultDisallowedByEnterpriseRule, sgp22.ProfileOperationResultDisallowedForRPM:
		if r.Operation == sgp22.DeleteProfile {
			return sgp22.ErrUndefined
		}
	case sgp22.ProfileOperationResultNoESIMPortAvailable:
		if r.Operation != sgp22.EnableProfile {
			return sgp22.ErrUndefined
		}
	default:
		return r.ProfileOperationResponse.Valid()
	}
	return &sgp22.ProfileOperationError{Operation: r.Operation, Result: r.Result}
}
