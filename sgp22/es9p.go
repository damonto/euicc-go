package sgp22

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
)

// ES9HandleNotificationRequest is used to handle a notification.
//
// See SGP.22 v3.1 §5.6.4, ES9+.HandleNotification.
type ES9HandleNotificationRequest struct {
	PendingNotification *bertlv.TLV `json:"pendingNotification"`
}

func (r *ES9HandleNotificationRequest) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/handleNotification")
}

func (r *ES9HandleNotificationRequest) RemoteResponse() *ES9HandleNotificationResponse {
	return new(ES9HandleNotificationResponse)
}

type ES9HandleNotificationResponse struct {
	Header *Header `json:"header"`
}

func (r *ES9HandleNotificationResponse) FunctionExecutionStatus() *ExecutionStatus {
	// HandleNotification does not return an ExecutionStatus.
	return &ExecutionStatus{Status: StatusExecutedSuccess}
}

// ES9CancelSessionRequest is used to cancel a session.
//
// See SGP.22 v3.1 §5.6.5, ES9+.CancelSession.
//
// See SGP.22 v3.1 §5.7.14, ES10b.CancelSession.
type ES9CancelSessionRequest struct {
	TransactionID HexString   `json:"transactionId"`
	Response      *bertlv.TLV `json:"cancelSessionResponse"`
}

func (r *ES9CancelSessionRequest) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/cancelSession")
}

func (r *ES9CancelSessionRequest) RemoteResponse() *ES9CancelSessionResponse {
	return new(ES9CancelSessionResponse)
}

func (r *ES9CancelSessionRequest) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 65) {
		return ErrUnexpectedTag
	}
	r.Response = tlv
	return nil
}

func (r *ES9CancelSessionRequest) Valid() error {
	return validateCardChoice(r.Response, r.TransactionID, r.Response.First(bertlv.ContextSpecific.Primitive(1)))
}

type ES9CancelSessionResponse struct {
	*Header `json:"header"`
}

// CardOperationError retains the operation tag and the eUICC result code.
type CardOperationError struct {
	TransactionID HexString
	Operation     bertlv.Tag
	Code          int
}

func (e *CardOperationError) Error() string {
	return fmt.Sprintf("eUICC operation %X returned code %d", []byte(e.Operation), e.Code)
}

func validateCardChoice(response *bertlv.TLV, idExpected []byte, failure *bertlv.TLV) error {
	if response == nil || len(response.Children) != 1 {
		return ErrUnexpectedTag
	}
	if ok := response.First(bertlv.ContextSpecific.Constructed(0)); ok != nil {
		return validateSignedChoice(ok, idExpected)
	}
	var code int
	if err := failure.UnmarshalValue(primitive.UnmarshalInt(&code)); err != nil {
		return errors.Join(ErrUnexpectedTag, err)
	}
	var id HexString
	if f := response.First(bertlv.ContextSpecific.Constructed(1)); f != nil {
		field := f.First(bertlv.ContextSpecific.Primitive(0))
		if field == nil || len(field.Value) == 0 || len(field.Value) > 16 {
			return ErrUnexpectedTag
		}
		id = field.Value
	}
	return &CardOperationError{TransactionID: id, Operation: response.Tag, Code: code}
}

func (*ES9HandleNotificationResponse) NotificationResponse() {}

// The signed response carries the transaction ID inside the first SEQUENCE.
func validateSignedChoice(ok *bertlv.TLV, expected []byte) error {
	signed := ok.First(bertlv.Universal.Constructed(16))
	id := signed.First(bertlv.ContextSpecific.Primitive(0))
	sig := ok.First(bertlv.Application.Primitive(55))
	if id == nil || len(expected) == 0 || !bytes.Equal(id.Value, expected) || sig == nil || len(sig.Value) != 64 {
		return ErrUnexpectedTag
	}
	return nil
}

func (*ES9CancelSessionRequest) Tag() bertlv.Tag { return bertlv.ContextSpecific.Constructed(65) }

// ValidateAuthenticateServerResponse checks the signed success or the error choice.
func ValidateAuthenticateServerResponse(response *bertlv.TLV, expected []byte) error {
	if response == nil || len(response.Children) != 1 {
		return ErrUnexpectedTag
	}
	if ok := response.First(bertlv.ContextSpecific.Constructed(0)); ok != nil {
		return validateSignedChoice(ok, expected)
	}
	failure := response.First(bertlv.ContextSpecific.Constructed(1))
	txn := failure.First(bertlv.ContextSpecific.Primitive(0))
	code := failure.First(bertlv.Universal.Primitive(2))
	if txn == nil || code == nil {
		return ErrUnexpectedTag
	}
	var decoded AuthenticateErrorCode
	if err := code.UnmarshalValue(primitive.UnmarshalInt(&decoded)); err != nil {
		return err
	}
	return &AuthenticateResponseError{TransactionID: txn.Value, ErrorCode: decoded}
}

type ES9BoundProfilePackageRequest[R any] struct {
	TransactionID HexString   `json:"transactionId"`
	Response      *bertlv.TLV `json:"prepareDownloadResponse"`
}

func (r *ES9BoundProfilePackageRequest[R]) URL(address *url.URL) *url.URL {
	return address.JoinPath("/gsma/rsp2/es9plus/getBoundProfilePackage")
}

func (r *ES9BoundProfilePackageRequest[R]) RemoteResponse() *ES9BoundProfilePackageResponse[R] {
	return new(ES9BoundProfilePackageResponse[R])
}

func (r *ES9BoundProfilePackageRequest[R]) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 33) {
		return ErrUnexpectedTag
	}
	r.Response = tlv
	return nil
}

func (r *ES9BoundProfilePackageRequest[R]) Valid() error {
	return validateCardChoice(r.Response, r.TransactionID, r.Response.First(bertlv.ContextSpecific.Constructed(1)).First(bertlv.Universal.Primitive(2)))
}

type ES9BoundProfilePackageResponse[R any] struct {
	*Header             `json:"header"`
	TransactionID       HexString   `json:"transactionId"`
	BoundProfilePackage *bertlv.TLV `json:"boundProfilePackage"`
}

func (r *ES9BoundProfilePackageResponse[R]) CardRequest() *LoadBoundProfilePackageRequest[R] {
	return &LoadBoundProfilePackageRequest[R]{BoundProfilePackage: r.BoundProfilePackage}
}

func (*ES9BoundProfilePackageRequest[R]) Tag() bertlv.Tag {
	return bertlv.ContextSpecific.Constructed(33)
}
