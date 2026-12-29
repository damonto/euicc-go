package sgp22

import (
	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

type (
	ListNotificationResponse        = sgp22.ListNotificationResponse[sgp22.NotificationEvent]
	LoadBoundProfilePackageResponse = sgp22.LoadBoundProfilePackageResponse
)
type LoadBoundProfilePackageRequest = sgp22.LoadBoundProfilePackageRequest[LoadBoundProfilePackageResponse]

type (
	RetrieveNotificationsListResponse = sgp22.RetrieveNotificationsListResponse[sgp22.PendingNotification, *sgp22.PendingNotification]
	RetrieveNotificationsListRequest  = sgp22.RetrieveNotificationsListRequest[sgp22.PendingNotification, *sgp22.PendingNotification]
)
type PrepareDownloadRequest = sgp22.PrepareDownloadRequest[LoadBoundProfilePackageResponse]

type ListNotificationRequest = sgp22.ListNotificationRequest[sgp22.NotificationEvent]

// AuthenticateServerRequest is used to authenticate the server.
//
// See https://aka.pw/sgp22/v2.5#page=195 (Section 5.7.13, ES10b.AuthenticateServer)
type AuthenticateServerRequest struct {
	CardCapabilities sgp22.CapabilityBits
	TransactionID    []byte
	Signed1          *bertlv.TLV
	Signature1       *bertlv.TLV
	UsedIssuer       *bertlv.TLV
	Certificate      *bertlv.TLV
	IMEI             IMEI
	MatchingID       []byte
	Capabilities     sgp22.DeviceCapabilities
}

func (r *AuthenticateServerRequest) CardResponse() *sgp22.AuthenticateClientRequest {
	return &sgp22.AuthenticateClientRequest{TransactionID: r.TransactionID}
}

func (r *AuthenticateServerRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	deviceInfo, err := sgp22.AuthenticationDeviceInfoForCard(r.IMEI, r.Capabilities, r.CardCapabilities)
	if err != nil {
		return nil, err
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

func (*AuthenticateServerRequest) Tag() bertlv.Tag { return []byte{0xBF, 0x38} }
