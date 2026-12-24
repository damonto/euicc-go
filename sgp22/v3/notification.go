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

type NotificationConfiguration = sgp22.NotificationConfiguration[NotificationEvent]
type NotificationConfigurationInfo = sgp22.NotificationConfigurationInfo[NotificationEvent]
type NotificationMetadata = sgp22.NotificationMetadata[NotificationEvent]
type PendingNotification sgp22.PendingNotification[NotificationEvent]

func (p *PendingNotification) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.Equal(bertlv.ContextSpecific.Constructed(1)) {
		return (*sgp22.PendingNotification[NotificationEvent])(p).UnmarshalBERTLV(tlv)
	}
	sig := tlv.First(bertlv.ContextSpecific.Primitive(1))
	if sig == nil || len(sig.Value) != 64 {
		return sgp22.ErrUnexpectedTag
	}
	var metadata NotificationMetadata
	if err := metadata.UnmarshalBERTLV(tlv.Select(bertlv.ContextSpecific.Constructed(0), metadata.Tag())); err != nil {
		return err
	}
	*p = PendingNotification{PendingNotification: tlv, Notification: &metadata}
	return nil
}

// InstallationResult returns the queued profile installation result, if present.
func (p PendingNotification) InstallationResult() (*LoadBoundProfilePackageResponse, error) {
	if raw := p.PendingNotification; raw != nil && raw.Tag.Equal(bertlv.ContextSpecific.Constructed(1)) {
		return nil, nil
	}
	result, err := sgp22.PendingNotification[NotificationEvent](p).InstallationResult()
	if result == nil {
		return nil, err
	}
	return &LoadBoundProfilePackageResponse{LoadBoundProfilePackageResponse: *result}, err
}
