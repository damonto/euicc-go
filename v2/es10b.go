package sgp22

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
)

// region Section 5.7.5, ES10b.PrepareDownload

// PrepareDownloadRequest is used to prepare a download.
// The activation code and the signed server flag can each require a confirmation code.
//
// See https://aka.pw/sgp22/v2.5#page=184 (Section 5.7.5, ES10b.PrepareDownload)
type PrepareDownloadRequest struct {
	TransactionID            []byte
	ProfileMetadata          *bertlv.TLV
	Signed2                  *bertlv.TLV
	Signature2               *bertlv.TLV
	Certificate              *bertlv.TLV
	ConfirmationCode         []byte
	ConfirmationCodeRequired bool
}

func (r *PrepareDownloadRequest) CardResponse() *ES9BoundProfilePackageRequest {
	return &ES9BoundProfilePackageRequest{TransactionID: r.TransactionID}
}

func (r *PrepareDownloadRequest) MarshalBERTLV() (*bertlv.TLV, error) {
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

func (r *PrepareDownloadRequest) HashedConfirmationCode() ([]byte, error) {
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
func (r *PrepareDownloadRequest) NeedConfirmationCode() (bool, error) {
	field := r.Signed2.First(bertlv.Universal.Primitive(1))
	var confirmationCodeRequired bool
	if err := field.UnmarshalValue(primitive.UnmarshalBool(&confirmationCodeRequired)); err != nil {
		return false, fmt.Errorf("decode confirmation code requirement: %w", err)
	}
	return confirmationCodeRequired || r.ConfirmationCodeRequired, nil
}

// endregion

// region Section 5.7.6, ES10b.LoadBoundProfilePackage

// LoadBoundProfilePackageRequest is used to load a bound profile package.
//
// See https://aka.pw/sgp22/v2.5#page=186 (Section 5.7.6, ES10b.LoadBoundProfilePackage)
//
// See https://aka.pw/sgp22/v2.5#page=35 (Section 2.5.6, ProfileInstallationResult)
type LoadBoundProfilePackageRequest struct {
	BoundProfilePackage *bertlv.TLV
}

func (r *LoadBoundProfilePackageRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	if r == nil || r.BoundProfilePackage == nil || !r.BoundProfilePackage.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 54) {
		return nil, errors.New("expected a BoundProfilePackage")
	}
	return r.BoundProfilePackage, nil
}

func (r *LoadBoundProfilePackageRequest) CardResponse() *LoadBoundProfilePackageResponse {
	return new(LoadBoundProfilePackageResponse)
}

type LoadBoundProfilePackageResponse struct {
	SMDPOID       string
	TransactionID []byte
	Notification  *NotificationMetadata
	FinalResult   *bertlv.TLV
	SignedResult  *bertlv.TLV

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
	oid, err := unmarshalOID(data.First(bertlv.Universal.Primitive(6)))
	if err != nil {
		return fmt.Errorf("installation result SM-DP+ OID: %w", err)
	}
	var notification NotificationMetadata
	if err := notification.UnmarshalBERTLV(data.First(bertlv.ContextSpecific.Constructed(47))); err != nil {
		return err
	}

	parsed := LoadBoundProfilePackageResponse{
		SMDPOID:       oid,
		TransactionID: id.Value,
		Notification:  &notification,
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

// endregion

// region Section 5.7.7, ES10b.GetEuiccChallenge

// GetEuiccChallengeRequest is used to get a challenge from the eUICC.
//
// See https://aka.pw/sgp22/v2.5#page=187 (Section 5.7.7, ES10b.GetEUICCChallenge)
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

// endregion

// region Section 5.7.8, ES10b.GetEuiccInfo

// GetEuiccInfoRequest is used to get eUICC information.
// The version specifies the format of the response.
// Version 1 is used for ES10b.EUICCInfo1 and version 2 is used for ES10b.EUICCInfo2.
//
// See https://aka.pw/sgp22/v2.5#page=187 (Section 5.7.8, ES10b.GetEUICCInfo)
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

// endregion

// region Section 5.7.9, ES10b.ListNotification

// ListNotificationRequest is used to list notifications.
//
// See https://aka.pw/sgp22/v2.5#page=191 (Section 5.7.9, ES10b.ListNotification)
type ListNotificationRequest struct {
	Filter map[NotificationEvent]bool
}

func (r *ListNotificationRequest) CardResponse() *ListNotificationResponse {
	return new(ListNotificationResponse)
}

func (r *ListNotificationRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	request := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(40))
	if len(r.Filter) == 0 {
		return request, nil
	}
	filter, err := bertlv.MarshalValue(
		bertlv.ContextSpecific.Primitive(1),
		primitive.MarshalNamedBits([]bool{
			r.Filter[NotificationEventInstall],
			r.Filter[NotificationEventEnable],
			r.Filter[NotificationEventDisable],
			r.Filter[NotificationEventDelete],
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("marshal notification filter: %w", err)
	}
	request.Children = append(request.Children, filter)
	return request, nil
}

type ListNotificationResponse struct {
	NotificationList       []*NotificationMetadata
	NotificationsListError *bertlv.TLV
}

func (r *ListNotificationResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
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
	var notification *NotificationMetadata
	for _, child := range tlv.Children {
		notification = new(NotificationMetadata)
		if err := notification.UnmarshalBERTLV(child); err != nil {
			return err
		}
		notifications = append(notifications, notification)
	}
	r.NotificationList = notifications
	return nil
}

func (r *ListNotificationResponse) Valid() error {
	if r.NotificationsListError == nil {
		return nil
	}
	return ErrUndefined
}

// endregion

// region Section 5.7.10, ES10b.RetrieveNotificationsList

// RetrieveNotificationsListRequest is used to retrieve a list of notifications.
//
// See https://aka.pw/sgp22/v2.5#page=191 (Section 5.7.10, ES10b.RetrieveNotificationsList)
type RetrieveNotificationsListRequest struct {
	SearchCriteria *bertlv.TLV
}

func (r *RetrieveNotificationsListRequest) CardResponse() *RetrieveNotificationsListResponse {
	return new(RetrieveNotificationsListResponse)
}

func (r *RetrieveNotificationsListRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	request := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(43))
	if r.SearchCriteria != nil {
		request.Children = append(request.Children, bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0), r.SearchCriteria))
	}
	return request, nil
}

type RetrieveNotificationsListResponse struct {
	NotificationList       []*PendingNotification
	NotificationsListError *bertlv.TLV
}

func (r *RetrieveNotificationsListResponse) UnmarshalBERTLV(tlv *bertlv.TLV) error {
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
	var notifications []*PendingNotification
	for _, child := range tlv.Children {
		notification := new(PendingNotification)
		if err := notification.UnmarshalBERTLV(child); err != nil {
			return err
		}
		notifications = append(notifications, notification)
	}
	r.NotificationList = notifications
	return nil
}

func (r *RetrieveNotificationsListResponse) Valid() error {
	if r.NotificationsListError == nil {
		return nil
	}
	return ErrUndefined
}

// endregion

// region Section 5.7.11, ES10b.RemoveNotificationFromList

// NotificationSentRequest is used to remove a notification from the list.
//
// See https://aka.pw/sgp22/v2.5#page=193 (Section 5.7.11, ES10b.RemoveNotificationFromList)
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

// endregion

// region Section 5.7.13, ES10b.AuthenticateServer

// AuthenticateServerRequest is used to authenticate the server.
//
// See https://aka.pw/sgp22/v2.5#page=195 (Section 5.7.13, ES10b.AuthenticateServer)
type AuthenticateServerRequest struct {
	TransactionID []byte
	Signed1       *bertlv.TLV
	Signature1    *bertlv.TLV
	UsedIssuer    *bertlv.TLV
	Certificate   *bertlv.TLV
	IMEI          IMEI
	MatchingID    []byte
	Capabilities  DeviceCapabilities
}

func (r *AuthenticateServerRequest) CardResponse() *ES9AuthenticateClientRequest {
	return &ES9AuthenticateClientRequest{TransactionID: r.TransactionID}
}

func (r *AuthenticateServerRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	if len(r.IMEI) != 4 && len(r.IMEI) != 8 {
		return nil, errors.New("IMEI must be 4 or 8 bytes")
	}
	caps, err := r.Capabilities.MarshalBERTLV()
	if err != nil {
		return nil, err
	}
	deviceInfo := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(1),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), r.IMEI[:4]),
		caps,
	)
	if len(r.IMEI) == 8 {
		deviceInfo.Children = append(deviceInfo.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(2), r.IMEI))
	}
	ctxParams1 := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0))
	if len(r.MatchingID) > 0 {
		ctxParams1.Children = append(ctxParams1.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), r.MatchingID))
	}
	ctxParams1.Children = append(ctxParams1.Children, deviceInfo)
	request := bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(56),
		r.Signed1,
		r.Signature1,
		r.UsedIssuer,
		r.Certificate,
		ctxParams1,
	)
	return request, nil
}

// endregion

// region Section 5.7.14, ES10b.CancelSession

// CancelSessionRequest is used to cancel a session.
//
// See https://aka.pw/sgp22/v2.5#page=197 (Section 5.7.14, ES10b.CancelSession)

type CancelSessionReason byte

const (
	CancelSessionReasonEndUserRejection      CancelSessionReason = 0
	CancelSessionReasonPostponed             CancelSessionReason = 1
	CancelSessionReasonTimeout               CancelSessionReason = 2
	CancelSessionReasonPPRNotAllowed         CancelSessionReason = 3
	CancelSessionReasonMetadataMismatch      CancelSessionReason = 4
	CancelSessionReasonLoadBppExecutionError CancelSessionReason = 5
	CancelSessionReasonUndefined             CancelSessionReason = 127
)

type CancelSessionRequest struct {
	TransactionID []byte
	Reason        CancelSessionReason
}

func (r *CancelSessionRequest) CardResponse() *ES9CancelSessionRequest {
	return &ES9CancelSessionRequest{TransactionID: r.TransactionID}
}

func (r *CancelSessionRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	request := bertlv.NewChildren(
		bertlv.ContextSpecific.Constructed(65),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), r.TransactionID),
		bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), []byte{byte(r.Reason)}),
	)
	return request, nil
}

// endregion
