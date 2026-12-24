package sgp22

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
)

// ProfileInfoListRequest is a request to get a list of profiles.
//
// See SGP.22 §5.7.15, ES10c.GetProfilesInfo.
type ProfileInfoListRequest[N any, P decodedPointer[N]] struct {
	SearchCriteria *bertlv.TLV
	Tags           []bertlv.Tag
}

func (r *ProfileInfoListRequest[N, P]) CardResponse() *ProfileInfoListResponse[N, P] {
	return new(ProfileInfoListResponse[N, P])
}

func (r *ProfileInfoListRequest[N, P]) MarshalBERTLV() (*bertlv.TLV, error) {
	request := bertlv.NewChildren(r.Tag())
	if r.SearchCriteria != nil {
		request.Children = append(request.Children, bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0), r.SearchCriteria))
	}
	if tags := encodeTagList(r.Tags); len(tags) > 0 {
		request.Children = append(request.Children, bertlv.NewValue(bertlv.Application.Primitive(28), tags))
	}
	return request, nil
}

func encodeTagList(tags []bertlv.Tag) []byte {
	var unique []byte
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		if !seen[string(tag)] {
			unique = append(unique, tag...)
			seen[string(tag)] = true
		}
	}
	return unique
}

type ProfileInfoListResponse[N any, P decodedPointer[N]] struct {
	ProfileList          []P
	ProfileInfoListError *bertlv.TLV
}

func (r *ProfileInfoListResponse[N, P]) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 45) {
		return ErrUnexpectedTag
	}
	if r.ProfileInfoListError = tlv.First(bertlv.ContextSpecific.Primitive(1)); r.ProfileInfoListError != nil {
		return r.Valid()
	}
	tlv = tlv.First(bertlv.ContextSpecific.Constructed(0))
	if tlv == nil {
		return ErrUnexpectedTag
	}
	var profile P
	profiles := make([]P, 0, len(tlv.Children))
	for _, child := range tlv.Children {
		profile = new(N)
		if err := profile.UnmarshalBERTLV(child); err != nil {
			return err
		}
		profiles = append(profiles, profile)
	}
	*r = ProfileInfoListResponse[N, P]{ProfileList: profiles}
	return nil
}

func (r *ProfileInfoListResponse[N, P]) Valid() error {
	if r.ProfileInfoListError == nil {
		return nil
	}
	var errorCode ProfileInfoListErrorCode
	if err := r.ProfileInfoListError.UnmarshalValue(primitive.UnmarshalInt(&errorCode)); err != nil {
		return err
	}
	switch errorCode {
	case ProfileInfoListErrorIncorrectInputValues:
		return ErrIncorrectInputValues
	case ProfileInfoListErrorUndefinedError:
		return ErrUndefined
	}
	return ErrUndefined
}

type (
	EnableProfileRequest struct {
		Identifier *bertlv.TLV
		Refresh    bool
	}
	EnableProfileResponse  struct{ Result ProfileOperationResult }
	DisableProfileRequest  EnableProfileRequest
	DisableProfileResponse EnableProfileResponse
	DeleteProfileRequest   EnableProfileRequest
	DeleteProfileResponse  EnableProfileResponse
)

type ProfileOperation byte

const (
	EnableProfile ProfileOperation = iota + 49
	DisableProfile
	DeleteProfile
)

type ProfileOperationRequest struct {
	Operation  ProfileOperation
	Identifier *bertlv.TLV
	Refresh    bool
}

func (r *ProfileOperationRequest) CardResponse() *ProfileOperationResponse {
	return &ProfileOperationResponse{
		Operation: r.Operation,
	}
}

type ProfileOperationResponse struct {
	Operation ProfileOperation
	Result    ProfileOperationResult
}

func (r *ProfileOperationRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	if r.Operation == DeleteProfile {
		return bertlv.NewChildren(
			bertlv.ContextSpecific.Constructed(uint64(r.Operation)),
			r.Identifier,
		), nil
	}
	refresh, err := bertlv.MarshalValue(
		bertlv.ContextSpecific.Primitive(1),
		primitive.MarshalBool(r.Refresh),
	)
	if err != nil {
		return nil, fmt.Errorf("marshal refresh flag: %w", err)
	}
	return bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(uint64(r.Operation)),
		bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0), r.Identifier),
		refresh,
	), nil
}

func (r *ProfileOperationResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, uint64(r.Operation)) {
		return ErrUnexpectedTag
	}
	return tlv.First(bertlv.ContextSpecific.Primitive(0)).
		UnmarshalValue(primitive.UnmarshalInt(&r.Result))
}

func (r *ProfileOperationResponse) Valid() error {
	switch r.Result {
	case ProfileOperationResultOK:
		return nil
	case ProfileOperationResultICCIDOrAIDNotFound,
		ProfileOperationResultProfileNotInDisabledState,
		ProfileOperationResultDisallowedByPolicy,
		ProfileOperationResultUndefinedError:
		return &ProfileOperationError{Operation: r.Operation, Result: r.Result}
	case ProfileOperationResultWrongProfileReenabling:
		if r.Operation == EnableProfile {
			return &ProfileOperationError{Operation: r.Operation, Result: r.Result}
		}
	case ProfileOperationResultCATBusy:
		if r.Operation == EnableProfile || r.Operation == DisableProfile {
			return &ProfileOperationError{Operation: r.Operation, Result: r.Result}
		}
	}
	return ErrUndefined
}

// EuiccMemoryResetRequest is a request to reset the eUICC memory.
//
// See SGP.22 §5.7.19, ES10c.eUICCMemoryReset.
type EuiccMemoryResetRequest struct {
	DeleteOperationalProfiles     bool
	DeleteFieldLoadedTestProfiles bool
	ResetDefaultSMDPAddress       bool
}

func (r *EuiccMemoryResetRequest) CardResponse() *EuiccMemoryResetResponse {
	return &EuiccMemoryResetResponse{resetAddress: r.ResetDefaultSMDPAddress}
}

func (r *EuiccMemoryResetRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	resetOptions, err := bertlv.MarshalValue(
		bertlv.ContextSpecific.Primitive(2),
		primitive.MarshalNamedBits([]bool{
			r.DeleteOperationalProfiles,
			r.DeleteFieldLoadedTestProfiles,
			r.ResetDefaultSMDPAddress,
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("marshal reset options: %w", err)
	}
	request := bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(52),
		resetOptions,
	)
	return request, nil
}

type EuiccMemoryResetResponse struct {
	resetAddress bool
	Result       EuiccMemoryResetResult
}

func (r *EuiccMemoryResetResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 52) {
		return ErrUnexpectedTag
	}
	return tlv.First(bertlv.ContextSpecific.Primitive(0)).
		UnmarshalValue(primitive.UnmarshalInt(&r.Result))
}

func (r *EuiccMemoryResetResponse) Valid() error {
	switch r.Result {
	case EuiccMemoryResetResultOK:
		return nil
	case EuiccMemoryResetResultNothingToDelete:
		if r.resetAddress {
			return nil
		}
		return ErrNothingToDelete
	case EuiccMemoryResetResultCATBusy:
		return ErrCatBusy
	case EuiccMemoryResetResultUndefinedError:
		return ErrUndefined
	}
	return ErrUndefined
}

// GetEuiccDataRequest is a request to get the eUICC data.
//
// See SGP.22 §5.7.20, ES10c.GetEID.
type GetEuiccDataRequest struct{}

func (r *GetEuiccDataRequest) CardResponse() *GetEuiccDataResponse {
	return new(GetEuiccDataResponse)
}

func (r *GetEuiccDataRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	request := bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(62),
		bertlv.NewValue(
			bertlv.Application.Primitive(28),
			bertlv.Application.Primitive(26),
		),
	)
	return request, nil
}

type GetEuiccDataResponse struct {
	EID []byte
}

func (r *GetEuiccDataResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 62) {
		return ErrUnexpectedTag
	}
	if tlv = tlv.First(bertlv.Application.Primitive(26)); tlv == nil {
		return errors.New("no eid found")
	}
	if len(tlv.Value) != 16 {
		return errors.New("EID must be 16 bytes")
	}
	r.EID = tlv.Value
	return nil
}

func (r *GetEuiccDataResponse) Valid() error {
	return nil
}

// SetNicknameRequest is a request to set the nickname of a profile.
//
// See SGP.22 §5.7.21, ES10c.SetNickname.
type SetNicknameRequest struct {
	ICCID    ICCID
	Nickname []byte
}

func (r *SetNicknameRequest) CardResponse() *SetNicknameResponse {
	return new(SetNicknameResponse)
}

func (r *SetNicknameRequest) Valid() error {
	if !utf8.Valid(r.Nickname) {
		return errors.New("nickname is not valid UTF-8")
	}
	if utf8.RuneCount(r.Nickname) > 64 {
		return errors.New("nickname is too long")
	}
	return nil
}

func (r *SetNicknameRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	if err := r.Valid(); err != nil {
		return nil, err
	}
	request := bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(41),
		bertlv.NewValue(bertlv.Application.Primitive(26), r.ICCID),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(16), r.Nickname),
	)
	return request, nil
}

type SetNicknameResponse struct {
	Result SetNicknameResult
}

func (r *SetNicknameResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 41) {
		return ErrUnexpectedTag
	}
	return tlv.First(bertlv.ContextSpecific.Primitive(0)).
		UnmarshalValue(primitive.UnmarshalInt(&r.Result))
}

func (r *SetNicknameResponse) Valid() error {
	switch r.Result {
	case SetNicknameResultOK:
		return nil
	case SetNicknameResultICCIDNotFound:
		return ErrICCIDNotFound
	case SetNicknameResultUndefinedError:
		return ErrUndefined
	}
	return ErrUndefined
}

func (*SetNicknameRequest) Tag() bertlv.Tag            { return []byte{0xBF, 0x29} }
func (*SetNicknameResponse) Tag() bertlv.Tag           { return []byte{0xBF, 0x29} }
func (*EnableProfileRequest) Tag() bertlv.Tag          { return []byte{0xBF, 0x31} }
func (*EnableProfileResponse) Tag() bertlv.Tag         { return []byte{0xBF, 0x31} }
func (*DisableProfileRequest) Tag() bertlv.Tag         { return []byte{0xBF, 0x32} }
func (*DisableProfileResponse) Tag() bertlv.Tag        { return []byte{0xBF, 0x32} }
func (*DeleteProfileRequest) Tag() bertlv.Tag          { return []byte{0xBF, 0x33} }
func (*DeleteProfileResponse) Tag() bertlv.Tag         { return []byte{0xBF, 0x33} }
func (*EuiccMemoryResetRequest) Tag() bertlv.Tag       { return []byte{0xBF, 0x34} }
func (*EuiccMemoryResetResponse) Tag() bertlv.Tag      { return []byte{0xBF, 0x34} }
func (*GetEuiccDataRequest) Tag() bertlv.Tag           { return []byte{0xBF, 0x3E} }
func (*GetEuiccDataResponse) Tag() bertlv.Tag          { return []byte{0xBF, 0x3E} }
func (*ProfileInfoListRequest[N, P]) Tag() bertlv.Tag  { return []byte{0xBF, 0x2D} }
func (*ProfileInfoListResponse[N, P]) Tag() bertlv.Tag { return []byte{0xBF, 0x2D} }
