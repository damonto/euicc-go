package sgp22

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
)

type decodedPointer[T any] interface {
	*T
	bertlv.Unmarshaler
}

// PrepareDownloadRequest is used to prepare a download.
// The activation code and the signed server flag can each require a confirmation code.
//
// See SGP.22 §5.7.5, ES10b.PrepareDownload.
type PrepareDownloadRequest[R any] struct {
	TransactionID            []byte
	ProfileMetadata          *bertlv.TLV
	Signed2                  *bertlv.TLV
	Signature2               *bertlv.TLV
	Certificate              *bertlv.TLV
	ConfirmationCode         []byte
	ConfirmationCodeRequired bool
}

func (r *PrepareDownloadRequest[R]) MarshalBERTLV() (*bertlv.TLV, error) {
	hashedConfirmationCode, err := r.HashedConfirmationCode()
	if err != nil {
		return nil, err
	}
	fields := []*bertlv.TLV{r.Signed2, r.Signature2}
	if hashedConfirmationCode != nil {
		fields = append(fields, bertlv.NewValue(bertlv.Universal.Primitive(4), hashedConfirmationCode))
	}
	fields = append(fields, r.Certificate)
	return bertlv.NewChildren(bertlv.ContextSpecific.Constructed(33), fields...), nil
}

func (r *PrepareDownloadRequest[R]) HashedConfirmationCode() ([]byte, error) {
	required, err := r.NeedConfirmationCode()
	if err != nil {
		return nil, err
	}
	if !required {
		return nil, nil
	}
	if len(r.ConfirmationCode) == 0 {
		return nil, errors.New("confirmation code is required")
	}
	confirmationCode := sha256.Sum256(r.ConfirmationCode)
	input := make([]byte, 0, len(confirmationCode)+len(r.TransactionID))
	input = append(input, confirmationCode[:]...)
	input = append(input, r.TransactionID...)
	hashed := sha256.Sum256(input)
	return hashed[:], nil
}

// NeedConfirmationCode combines the activation code requirement with the signed SM-DP+ flag.
func (r *PrepareDownloadRequest[R]) NeedConfirmationCode() (bool, error) {
	field := r.Signed2.First(bertlv.Universal.Primitive(1))
	var confirmationCodeRequired bool
	if err := field.UnmarshalValue(primitive.UnmarshalBool(&confirmationCodeRequired)); err != nil {
		return false, fmt.Errorf("decode confirmation code requirement: %w", err)
	}
	return confirmationCodeRequired || r.ConfirmationCodeRequired, nil
}

// LoadBoundProfilePackageRequest is used to load a bound profile package.
//
// See SGP.22 §5.7.6, ES10b.LoadBoundProfilePackage.
//
// See SGP.22 §2.5.6, ProfileInstallationResult.
type LoadBoundProfilePackageRequest[R any] struct {
	BoundProfilePackage *bertlv.TLV
}

func (r *LoadBoundProfilePackageRequest[R]) MarshalBERTLV() (*bertlv.TLV, error) {
	if r == nil || r.BoundProfilePackage == nil || !r.BoundProfilePackage.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 54) {
		return nil, errors.New("expected a BoundProfilePackage")
	}
	return r.BoundProfilePackage, nil
}

func (*LoadBoundProfilePackageRequest[R]) CardResponse() *R {
	return new(R)
}

type LoadBoundProfilePackageResponse struct {
	SMDPOID       string
	TransactionID []byte
	Notification  *NotificationMetadata
	FinalResult   *bertlv.TLV
	SignedResult  *bertlv.TLV
	// RPMPending reports a follow-up RPM operation announced by the download session.
	RPMPending bool

	aid     ISDPAID
	failure *LoadBoundProfilePackageError
}

func (r *LoadBoundProfilePackageResponse) UnmarshalBinary(data []byte) error {
	var tlv bertlv.TLV
	if err := tlv.UnmarshalBinary(data); err != nil {
		return err
	}
	return r.UnmarshalBERTLV(&tlv)
}

// UnmarshalBERTLV decodes the signed result. Valid reports any installation
// failure recorded by the card.
func (r *LoadBoundProfilePackageResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	return r.Decode(tlv, NotificationEventDelete)
}

// Decode reads the installation result with the edition's notification events.
func (r *LoadBoundProfilePackageResponse) Decode(tlv *bertlv.TLV, maxEvent NotificationEvent) error {
	if tlv == nil || !tlv.Tag.Equal(bertlv.ContextSpecific.Constructed(55)) {
		return ErrUnexpectedTag
	}
	if sig := tlv.First(bertlv.Application.Primitive(55)); sig == nil || len(sig.Value) != 64 {
		return ErrUnexpectedTag
	}

	data := tlv.First(bertlv.ContextSpecific.Constructed(39))
	id := data.First(bertlv.ContextSpecific.Primitive(0))
	if id == nil || len(id.Value) < 1 || len(id.Value) > 16 {
		return ErrUnexpectedTag
	}
	oid, err := DecodeOID(data.First(bertlv.Universal.Primitive(6)))
	if err != nil {
		return fmt.Errorf("installation result SM-DP+ OID: %w", err)
	}
	notification := new(NotificationMetadata)
	if err := notification.Decode(data.First(bertlv.ContextSpecific.Constructed(47)), maxEvent); err != nil {
		return err
	}

	parsed := LoadBoundProfilePackageResponse{
		SMDPOID:       oid,
		TransactionID: id.Value,
		Notification:  notification,
		FinalResult:   data.First(bertlv.ContextSpecific.Constructed(2)),
		SignedResult:  tlv,
	}
	if err := parsed.unmarshalFinalResult(); err != nil {
		return err
	}
	*r = parsed
	return nil
}

func (r *LoadBoundProfilePackageResponse) unmarshalFinalResult() error {
	if r.FinalResult == nil || len(r.FinalResult.Children) != 1 || r.FinalResult.Children[0] == nil {
		return ErrUnexpectedTag
	}
	choice := r.FinalResult.Children[0]
	switch {
	case choice.Tag.Equal(bertlv.ContextSpecific.Constructed(0)):
		aid := choice.First(TagISDPAID)
		if aid == nil || len(aid.Value) < 5 || len(aid.Value) > 16 {
			return ErrUnexpectedTag
		}
		r.aid = aid.Value
	case choice.Tag.Equal(bertlv.ContextSpecific.Constructed(1)):
		var failure LoadBoundProfilePackageError
		if err := choice.First(bertlv.ContextSpecific.Primitive(0)).UnmarshalValue(primitive.UnmarshalInt(&failure.BPPCommandID)); err != nil {
			return err
		}
		if err := choice.First(bertlv.ContextSpecific.Primitive(1)).UnmarshalValue(primitive.UnmarshalInt(&failure.ErrorReason)); err != nil {
			return err
		}
		r.failure = &failure
	default:
		return ErrUnexpectedTag
	}
	return nil
}

func (r *LoadBoundProfilePackageResponse) ISDPAID() ISDPAID { return r.aid }

func (r *LoadBoundProfilePackageResponse) Valid() error {
	if r.failure != nil {
		return r.failure
	}
	if r.aid == nil {
		return ErrUnexpectedTag
	}
	return nil
}

// GetEuiccChallengeRequest is used to get a challenge from the eUICC.
//
// See SGP.22 §5.7.7, ES10b.GetEUICCChallenge.
type GetEuiccChallengeRequest struct{}

func (r *GetEuiccChallengeRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	return bertlv.NewChildren(bertlv.ContextSpecific.Constructed(46)), nil
}

func (r *GetEuiccChallengeRequest) CardResponse() *GetEuiccChallengeResponse {
	return new(GetEuiccChallengeResponse)
}

type GetEuiccChallengeResponse struct {
	Challenge []byte
}

func (r *GetEuiccChallengeResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 46) {
		return ErrUnexpectedTag
	}
	field := tlv.First(bertlv.ContextSpecific.Primitive(0))
	if field == nil || len(field.Value) != 16 {
		return errors.New("challenge must be 16 bytes")
	}
	r.Challenge = field.Value
	return nil
}

func (r *GetEuiccChallengeResponse) Valid() error {
	return nil
}

// GetEuiccInfoRequest is used to get eUICC information.
// The version specifies the format of the response.
// Version 1 is used for ES10b.EUICCInfo1 and version 2 is used for ES10b.EUICCInfo2.
//
// See SGP.22 §5.7.8, ES10b.GetEUICCInfo.
type EuiccInfoVersion int

const (
	EuiccInfoVersion1 EuiccInfoVersion = 1
	EuiccInfoVersion2 EuiccInfoVersion = 2
)

type GetEuiccInfoRequest struct {
	Version EuiccInfoVersion
}

func (r *GetEuiccInfoRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	switch r.Version {
	case EuiccInfoVersion1:
		return bertlv.NewChildren(bertlv.ContextSpecific.Constructed(32)), nil
	case EuiccInfoVersion2:
		return bertlv.NewChildren(bertlv.ContextSpecific.Constructed(34)), nil
	}
	return nil, errors.New("unsupported version")
}

func (r *GetEuiccInfoRequest) CardResponse() *GetEuiccInfoResponse {
	return &GetEuiccInfoResponse{Version: r.Version}
}

type GetEuiccInfoResponse struct {
	Version  EuiccInfoVersion
	Response *bertlv.TLV
}

func (r *GetEuiccInfoResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if !(tlv.Tag.ContextSpecific() && tlv.Tag.Constructed()) {
		return ErrUnexpectedTag
	}
	if value := tlv.Tag.Value(); (r.Version == 1 && value == 32) || (r.Version == 2 && value == 34) {
		r.Response = tlv
		return nil
	}
	return ErrUnexpectedTag
}

func (r *GetEuiccInfoResponse) Valid() error {
	return nil
}

// ListNotificationRequest filters the card's pending notifications by event.
type ListNotificationRequest[E NotificationEventCode] struct {
	Filter map[E]bool
}

func (r *ListNotificationRequest[E]) CardResponse() *ListNotificationResponse[E] {
	return new(ListNotificationResponse[E])
}

func (r *ListNotificationRequest[E]) MarshalBERTLV() (*bertlv.TLV, error) {
	request := bertlv.NewChildren(r.Tag())
	if len(r.Filter) == 0 {
		return request, nil
	}
	var event E
	bits := make([]bool, int(event.MaxEvent())+1)
	for i := range bits {
		bits[i] = r.Filter[E(i)]
	}
	filter, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(1), primitive.MarshalNamedBits(bits))
	if err != nil {
		return nil, fmt.Errorf("marshal notification filter: %w", err)
	}
	request.Children = append(request.Children, filter)
	return request, nil
}

type ListNotificationResponse[E NotificationEventCode] struct {
	NotificationList       []*NotificationMetadata
	NotificationsListError *bertlv.TLV
}

func (r *ListNotificationResponse[E]) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 40) {
		return ErrUnexpectedTag
	}
	if r.NotificationsListError = tlv.First(bertlv.ContextSpecific.Primitive(1)); r.NotificationsListError != nil {
		return r.Valid()
	}
	tlv = tlv.First(bertlv.ContextSpecific.Constructed(0))
	if tlv == nil {
		return ErrUnexpectedTag
	}
	notifications := make([]*NotificationMetadata, 0, len(tlv.Children))
	for _, child := range tlv.Children {
		notification := new(NotificationMetadata)
		var event E
		if err := notification.Decode(child, NotificationEvent(event.MaxEvent())); err != nil {
			return err
		}
		notifications = append(notifications, notification)
	}
	r.NotificationList = notifications
	return nil
}

func (r *ListNotificationResponse[E]) Valid() error {
	if r.NotificationsListError == nil {
		return nil
	}
	return ErrUndefined
}

// RetrieveNotificationsListRequest is used to retrieve a list of notifications.
//
// See SGP.22 §5.7.10, ES10b.RetrieveNotificationsList.
type RetrieveNotificationsListRequest[N any, P decodedPointer[N]] struct {
	SearchCriteria *bertlv.TLV
}

func (r *RetrieveNotificationsListRequest[N, P]) CardResponse() *RetrieveNotificationsListResponse[N, P] {
	return new(RetrieveNotificationsListResponse[N, P])
}

func (r *RetrieveNotificationsListRequest[N, P]) MarshalBERTLV() (*bertlv.TLV, error) {
	request := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(43))
	if r.SearchCriteria != nil {
		request.Children = append(request.Children, bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0), r.SearchCriteria))
	}
	return request, nil
}

type RetrieveNotificationsListResponse[N any, P decodedPointer[N]] struct {
	NotificationList       []P
	NotificationsListError *bertlv.TLV
}

func (r *RetrieveNotificationsListResponse[N, P]) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 43) {
		return ErrUnexpectedTag
	}
	if r.NotificationsListError = tlv.First(bertlv.ContextSpecific.Primitive(1)); r.NotificationsListError != nil {
		return r.Valid()
	}
	tlv = tlv.First(bertlv.ContextSpecific.Constructed(0))
	if tlv == nil {
		return ErrUnexpectedTag
	}
	var notifications []P
	for _, child := range tlv.Children {
		notification := P(new(N))
		if err := notification.UnmarshalBERTLV(child); err != nil {
			return err
		}
		notifications = append(notifications, notification)
	}
	r.NotificationList = notifications
	return nil
}

func (r *RetrieveNotificationsListResponse[N, P]) Valid() error {
	if r.NotificationsListError == nil {
		return nil
	}
	return ErrUndefined
}

// NotificationSentRequest is used to remove a notification from the list.
//
// See SGP.22 §5.7.11, ES10b.RemoveNotificationFromList.
type NotificationSentRequest struct {
	SequenceNumber SequenceNumber
}

func (r *NotificationSentRequest) CardResponse() *NotificationSentResponse {
	return new(NotificationSentResponse)
}

func (r *NotificationSentRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	sequenceNumber, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(0), &r.SequenceNumber)
	if err != nil {
		return nil, fmt.Errorf("marshal notification sequence number: %w", err)
	}
	request := bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(48),
		sequenceNumber,
	)
	return request, nil
}

type NotificationSentResponse struct {
	DeleteNotificationStatus DeleteNotificationStatus
}

func (r *NotificationSentResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 48) {
		return ErrUnexpectedTag
	}
	return tlv.First(bertlv.ContextSpecific.Primitive(0)).
		UnmarshalValue(primitive.UnmarshalInt(&r.DeleteNotificationStatus))
}

func (r *NotificationSentResponse) Valid() error {
	switch r.DeleteNotificationStatus {
	case DeleteNotificationStatusOK:
		return nil
	case DeleteNotificationStatusNothingToDelete:
		return ErrNothingToDelete
	case DeleteNotificationStatusUndefinedError:
		return ErrUndefined
	}
	return ErrUndefined
}

type CancelSessionReason byte

const (
	CancelSessionReasonEndUserRejection      CancelSessionReason = 0
	CancelSessionReasonPostponed             CancelSessionReason = 1
	CancelSessionReasonTimeout               CancelSessionReason = 2
	CancelSessionReasonPPRNotAllowed         CancelSessionReason = 3
	CancelSessionReasonMetadataMismatch      CancelSessionReason = 4
	CancelSessionReasonLoadBppExecutionError CancelSessionReason = 5

	CancelSessionReasonUndefined CancelSessionReason = 127
)

type CancelSessionRequest struct {
	TransactionID []byte
	Reason        CancelSessionReason
}

func (r *CancelSessionRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	request := bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(65),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), r.TransactionID),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), []byte{byte(r.Reason)}),
	)
	return request, nil
}

func (*PrepareDownloadRequest[R]) Tag() bertlv.Tag   { return []byte{0xBF, 0x21} }
func (*GetEuiccChallengeRequest) Tag() bertlv.Tag    { return []byte{0xBF, 0x2E} }
func (*GetEuiccChallengeResponse) Tag() bertlv.Tag   { return []byte{0xBF, 0x2E} }
func (*NotificationSentRequest) Tag() bertlv.Tag     { return []byte{0xBF, 0x30} }
func (*NotificationSentResponse) Tag() bertlv.Tag    { return []byte{0xBF, 0x30} }
func (*CancelSessionRequest) Tag() bertlv.Tag        { return []byte{0xBF, 0x41} }
func (*ListNotificationResponse[E]) Tag() bertlv.Tag { return []byte{0xBF, 0x28} }

func (*ListNotificationRequest[E]) Tag() bertlv.Tag { return []byte{0xbf, 0x28} }

// AuthenticationDeviceInfo encodes the TAC, terminal capabilities and optional full IMEI.
func AuthenticationDeviceInfo(imei []byte, capabilities bertlv.Marshaler) (*bertlv.TLV, error) {
	return AuthenticationDeviceInfoForCard(imei, capabilities, nil)
}

// AuthenticationDeviceInfoForCard limits the encoded terminal capabilities and
// optional DeviceInfo fields to those supported by the card. A nil capability
// list leaves the supplied fields unrestricted.
func AuthenticationDeviceInfoForCard(imei []byte, capabilities bertlv.Marshaler, cardCaps CapabilityBits, extensions ...*bertlv.TLV) (*bertlv.TLV, error) {
	if len(imei) != 4 && len(imei) != 8 {
		return nil, errors.New("IMEI must be 4 or 8 bytes")
	}
	caps, err := capabilities.MarshalBERTLV()
	if err != nil {
		return nil, err
	}
	info := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(1), bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), imei[:4]), caps)
	if len(imei) == 8 {
		info.Children = append(info.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(2), imei))
	}
	if cardCaps != nil && !cardCaps.Has(RSPDeviceInfoExtensibility) {
		caps.Children = slices.DeleteFunc(caps.Children, func(field *bertlv.TLV) bool {
			return field.Tag.Value() > uint64(Contactless)
		})
		return info, nil
	}
	for _, field := range extensions {
		if field != nil {
			info.Children = append(info.Children, field)
		}
	}
	return info, nil
}

func (r *CancelSessionRequest) CardResponse() *ES9CancelSessionRequest {
	return &ES9CancelSessionRequest{TransactionID: r.TransactionID}
}

func (r *PrepareDownloadRequest[R]) CardResponse() *ES9BoundProfilePackageRequest[R] {
	return &ES9BoundProfilePackageRequest[R]{TransactionID: r.TransactionID}
}
