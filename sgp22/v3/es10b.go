package sgp22

import (
	"errors"
	"fmt"
	"slices"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
)

const (
	CancelSessionReasonSessionAborted                 sgp22.CancelSessionReason = 16
	CancelSessionReasonEnterpriseProfilesNotSupported sgp22.CancelSessionReason = 17
	CancelSessionReasonEmptyProfileOrSPName           sgp22.CancelSessionReason = 25
	CancelSessionReasonEnterpriseRulesNotAllowed      sgp22.CancelSessionReason = 18
	CancelSessionReasonLPRNotSupported                sgp22.CancelSessionReason = 23
	CancelSessionReasonInvalidRPMPackage              sgp22.CancelSessionReason = 28
	CancelSessionReasonLoadRPMPackageError            sgp22.CancelSessionReason = 29
)

type ListNotificationResponse = sgp22.ListNotificationResponse[NotificationEvent]
type LoadBoundProfilePackageResponse struct {
	sgp22.LoadBoundProfilePackageResponse[NotificationEvent]
	// RPMPending reports the follow-up RPM operation announced by the signed download session.
	RPMPending bool
}

func (r *LoadBoundProfilePackageResponse) UnmarshalBERTLV(t *bertlv.TLV) error {
	if err := r.LoadBoundProfilePackageResponse.UnmarshalBERTLV(t); err != nil {
		return err
	}
	r.RPMPending = false
	return nil
}

func (r *LoadBoundProfilePackageResponse) UnmarshalBinary(data []byte) error {
	var t bertlv.TLV
	if err := t.UnmarshalBinary(data); err != nil {
		return err
	}
	return r.UnmarshalBERTLV(&t)
}

type LoadBoundProfilePackageRequest = sgp22.LoadBoundProfilePackageRequest[LoadBoundProfilePackageResponse]

type (
	RetrieveNotificationsListResponse = sgp22.RetrieveNotificationsListResponse[PendingNotification, *PendingNotification]
	RetrieveNotificationsListRequest  = sgp22.RetrieveNotificationsListRequest[PendingNotification, *PendingNotification]
)
type PrepareDownloadRequest = sgp22.PrepareDownloadRequest[LoadBoundProfilePackageResponse]

type ListNotificationRequest sgp22.ListNotificationRequest[NotificationEvent]

func (*ListNotificationRequest) CardResponse() *ListNotificationResponse {
	return new(ListNotificationResponse)
}

func (r *ListNotificationRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	for event := range r.Filter {
		if event > NotificationEventRPMResult {
			return nil, fmt.Errorf("unknown notification event %d", event)
		}
	}
	return (*sgp22.ListNotificationRequest[NotificationEvent])(r).MarshalBERTLV()
}

// AuthenticateServerRequest is used to authenticate the server.
//
// See SGP.22 v3.1 §5.7.13, ES10b.AuthenticateServer.
type AuthenticateServerRequest struct {
	LegacyCard                 bool
	CardCapabilities           sgp22.CapabilityBits
	ContextKind                byte // 0 common authentication, 1 device change, 2 profile recovery
	Operation                  byte // bit 0 profile download, bit 1 RPM
	ICCID                      sgp22.ICCID
	TargetEID, TargetTAC       []byte
	MatchingIDSource           *bertlv.TLV
	LPARSPCapability           *bertlv.TLV
	OtherCertsInChain, CRLList *bertlv.TLV
	DeleteNotificationForDC    *bertlv.TLV
	DeviceTestMode             bool
	TransactionID              []byte
	Signed1                    *bertlv.TLV
	Signature1                 *bertlv.TLV
	UsedIssuer                 *bertlv.TLV
	Certificate                *bertlv.TLV
	IMEI                       IMEI
	MatchingID                 []byte
	Capabilities               DeviceCapabilities
}

func (r *AuthenticateServerRequest) CardResponse() *ES9AuthenticateClientRequest {
	return &ES9AuthenticateClientRequest{LegacyCard: r.LegacyCard, TransactionID: r.TransactionID, DeleteNotificationForDC: r.DeleteNotificationForDC}
}

func (r *AuthenticateServerRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	// §4.2 and Annex N define the IMEI layout by LPA edition. The card
	// capability controls only the fields marked DeviceInfoExtensibilitySupported.
	deviceInfo, err := sgp22.AuthenticationDeviceInfo(r.IMEI, r.Capabilities)
	if err != nil {
		return nil, err
	}
	extended := r.CardCapabilities.Has(sgp22.RSPDeviceInfoExtensibility) || (!r.LegacyCard && r.CardCapabilities == nil)
	if !extended {
		caps := deviceInfo.First(bertlv.ContextSpecific.Constructed(1))
		caps.Children = slices.DeleteFunc(caps.Children, func(field *bertlv.TLV) bool {
			return field.Tag.Value() > uint64(sgp22.Contactless)
		})
	}
	if extended && r.DeviceTestMode {
		deviceInfo.Children = append(deviceInfo.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(4), nil))
	}
	if extended && r.LPARSPCapability != nil {
		deviceInfo.Children = append(deviceInfo.Children, r.LPARSPCapability)
	}
	if r.ContextKind != 0 && (r.MatchingID != nil || r.Operation != 0 || r.MatchingIDSource != nil) {
		return nil, errors.New("common authentication fields in device-change context")
	}
	if r.ContextKind != 1 && (r.TargetEID != nil || r.TargetTAC != nil) {
		return nil, errors.New("target device identity outside of device change")
	}
	if len(r.ICCID) != 0 && len(r.ICCID) != 10 {
		return nil, errors.New("invalid authentication ICCID")
	}
	if r.ContextKind > 2 {
		return nil, errors.New("invalid authentication context")
	}
	ctxParams1 := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(uint64(r.ContextKind)))
	if r.ContextKind != 0 {
		if len(r.ICCID) != 10 {
			return nil, errors.New("device change and recovery require an ICCID")
		}
		ctxParams1.Children = append(ctxParams1.Children, bertlv.NewValue(sgp22.TagICCID, r.ICCID))
	}
	if len(r.MatchingID) > 0 {
		ctxParams1.Children = append(ctxParams1.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), r.MatchingID))
	}
	ctxParams1.Children = append(ctxParams1.Children, deviceInfo)
	switch r.ContextKind {
	case 0:
		if r.Operation > 3 {
			return nil, errors.New("invalid RSP operation")
		}
		if r.Operation > 1 {
			field, err := bertlv.MarshalValue(bertlv.ContextSpecific.Primitive(2), primitive.MarshalNamedBits([]bool{r.Operation&1 != 0, r.Operation&2 != 0}))
			if err != nil {
				return nil, err
			}
			ctxParams1.Children = append(ctxParams1.Children, field)
		}
		if len(r.ICCID) > 0 {
			ctxParams1.Children = append(ctxParams1.Children, bertlv.NewValue(sgp22.TagICCID, r.ICCID))
		}
		if r.MatchingIDSource != nil {
			ctxParams1.Children = append(ctxParams1.Children, bertlv.NewChildren(bertlv.ContextSpecific.Constructed(3), r.MatchingIDSource))
		}
	case 1:
		if r.TargetEID != nil {
			if len(r.TargetEID) != 16 {
				return nil, errors.New("invalid target EID")
			}
			ctxParams1.Children = append(ctxParams1.Children, bertlv.NewValue(bertlv.Application.Primitive(26), r.TargetEID))
		}
		if r.TargetTAC != nil {
			if len(r.TargetTAC) != 4 {
				return nil, errors.New("invalid target TAC")
			}
			ctxParams1.Children = append(ctxParams1.Children, bertlv.NewValue(bertlv.ContextSpecific.Primitive(2), r.TargetTAC))
		}
	}
	request := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(56), r.Signed1, r.Signature1)
	if r.UsedIssuer != nil {
		request.Children = append(request.Children, r.UsedIssuer)
	}
	request.Children = append(request.Children, r.Certificate, ctxParams1)
	for _, extra := range []*bertlv.TLV{r.OtherCertsInChain, r.CRLList} {
		if extra != nil {
			request.Children = append(request.Children, extra)
		}
	}
	return request, nil
}

func (*ListNotificationRequest) Tag() bertlv.Tag   { return []byte{0xBF, 0x28} }
func (*AuthenticateServerRequest) Tag() bertlv.Tag { return []byte{0xBF, 0x38} }
