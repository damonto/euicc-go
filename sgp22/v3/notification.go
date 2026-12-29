package sgp22

import (
	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

type NotificationEvent byte

const (
	NotificationEventInstall    NotificationEvent = 0
	NotificationEventEnable     NotificationEvent = 1
	NotificationEventDisable    NotificationEvent = 2
	NotificationEventDelete     NotificationEvent = 3
	NotificationEventRPMEnable  NotificationEvent = 4
	NotificationEventRPMDisable NotificationEvent = 5
	NotificationEventRPMDelete  NotificationEvent = 6
	NotificationEventRPMResult  NotificationEvent = 7
)

func (NotificationEvent) MaxEvent() byte { return byte(NotificationEventRPMResult) }
func (n *NotificationEvent) UnmarshalBinary(data []byte) error {
	return sgp22.DecodeNotificationEvent(n, data)
}
func (n NotificationEvent) MarshalBinary() ([]byte, error) { return sgp22.EncodeNotificationEvent(n) }

type NotificationConfigurationInfo sgp22.NotificationConfigurationInfo
type NotificationMetadata sgp22.NotificationMetadata

func (n *NotificationConfigurationInfo) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	return (*sgp22.NotificationConfigurationInfo)(n).Decode(tlv, sgp22.NotificationEventRPMResult)
}

func (n *NotificationMetadata) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	return (*sgp22.NotificationMetadata)(n).Decode(tlv, sgp22.NotificationEventRPMResult)
}

func (n *NotificationMetadata) Tag() bertlv.Tag { return (*sgp22.NotificationMetadata)(n).Tag() }

type PendingNotification sgp22.PendingNotification

func (p *PendingNotification) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.Equal(bertlv.ContextSpecific.Constructed(1)) {
		return (*sgp22.PendingNotification)(p).Decode(tlv, sgp22.NotificationEventRPMResult)
	}
	sig := tlv.First(bertlv.ContextSpecific.Primitive(1))
	if sig == nil || len(sig.Value) != 64 {
		return sgp22.ErrUnexpectedTag
	}
	var metadata sgp22.NotificationMetadata
	if err := metadata.Decode(tlv.Select(bertlv.ContextSpecific.Constructed(0), metadata.Tag()), sgp22.NotificationEventRPMResult); err != nil {
		return err
	}
	*p = PendingNotification{PendingNotification: tlv, Notification: &metadata}
	return nil
}

// InstallationResult returns the queued profile installation result, if present.
func (p PendingNotification) InstallationResult() (*LoadBoundProfilePackageResponse, error) {
	result, err := sgp22.PendingNotification(p).InstallationResult()
	if result == nil {
		return nil, err
	}
	return &LoadBoundProfilePackageResponse{LoadBoundProfilePackageResponse: *result}, err
}
