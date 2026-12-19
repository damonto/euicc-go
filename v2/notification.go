package sgp22

import (
	"errors"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
)

type SequenceNumber int64

func (n SequenceNumber) MarshalBinary() ([]byte, error) {
	return primitive.MarshalInt(n).MarshalBinary()
}

type NotificationEvent byte

const (
	NotificationEventInstall NotificationEvent = 0
	NotificationEventEnable  NotificationEvent = 1
	NotificationEventDisable NotificationEvent = 2
	NotificationEventDelete  NotificationEvent = 3
)

func (n *NotificationEvent) UnmarshalBinary(data []byte) error {
	events, err := notificationEvents(data)
	if err != nil {
		return err
	}
	if len(events) != 1 {
		return errors.New("notification event has multiple bits set")
	}
	*n = events[0]
	return nil
}

func (n NotificationEvent) MarshalBinary() ([]byte, error) {
	if n > NotificationEventDelete {
		return nil, errors.New("invalid notification event")
	}
	bits := make([]bool, NotificationEventDelete+1)
	bits[n] = true
	return primitive.MarshalNamedBits(bits).MarshalBinary()
}

type NotificationConfiguration struct {
	ProfileManagementOperations []NotificationEvent
	Address                     string
}

type NotificationConfigurationInfo []*NotificationConfiguration

func (n *NotificationConfigurationInfo) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.Equal(TagNotificationConfigurationInfo) {
		return ErrUnexpectedTag
	}
	configs := make(NotificationConfigurationInfo, 0, len(tlv.Children))
	for _, child := range tlv.Children {
		if child == nil || !child.Tag.If(bertlv.Universal, bertlv.Constructed, 16) {
			return ErrUnexpectedTag
		}
		operation := child.First(bertlv.ContextSpecific.Primitive(0))
		address := child.First(bertlv.ContextSpecific.Primitive(1))
		if operation == nil || address == nil {
			return ErrUnexpectedTag
		}
		events, err := notificationEvents(operation.Value)
		if err != nil {
			return err
		}
		configs = append(configs, &NotificationConfiguration{
			Address:                     string(address.Value),
			ProfileManagementOperations: events,
		})
	}
	*n = configs
	return nil
}

func notificationEvents(data []byte) ([]NotificationEvent, error) {
	var bits []bool
	if err := primitive.UnmarshalBitString(&bits).UnmarshalBinary(data); err != nil {
		return nil, err
	}
	events := make([]NotificationEvent, 0, NotificationEventDelete+1)
	for index, bit := range bits {
		if !bit {
			continue
		}
		if index > int(NotificationEventDelete) {
			return nil, errors.New("invalid notification event")
		}
		events = append(events, NotificationEvent(index))
	}
	if len(events) == 0 {
		return nil, errors.New("notification event has no bits set")
	}
	return events, nil
}

type NotificationMetadata struct {
	SequenceNumber             SequenceNumber
	ProfileManagementOperation NotificationEvent
	Address                    string
	ICCID                      ICCID
}

func (n *NotificationMetadata) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 47) {
		return ErrUnexpectedTag
	}
	address := tlv.First(bertlv.Universal.Primitive(12))
	if address == nil {
		return ErrUnexpectedTag
	}
	parsed := NotificationMetadata{Address: string(address.Value)}
	if err := tlv.First(bertlv.ContextSpecific.Primitive(0)).
		UnmarshalValue(primitive.UnmarshalInt(&parsed.SequenceNumber)); err != nil {
		return err
	}
	if iccid := tlv.First(bertlv.Application.Primitive(26)); iccid != nil {
		parsed.ICCID = iccid.Value
	}
	if err := tlv.First(bertlv.ContextSpecific.Primitive(1)).
		UnmarshalValue(&parsed.ProfileManagementOperation); err != nil {
		return err
	}
	*n = parsed
	return nil
}

type PendingNotification struct {
	PendingNotification *bertlv.TLV
	Notification        *NotificationMetadata
}

func (p *PendingNotification) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || len(tlv.Children) == 0 {
		return errors.New("notification does not exist")
	}
	var metadata *bertlv.TLV
	switch {
	case tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 55):
		metadata = tlv.Select(
			bertlv.ContextSpecific.Constructed(39),
			bertlv.ContextSpecific.Constructed(47),
		)
	case tlv.Tag.If(bertlv.Universal, bertlv.Constructed, 16):
		metadata = tlv.First(bertlv.ContextSpecific.Constructed(47))
	default:
		return ErrUnexpectedTag
	}
	var notification NotificationMetadata
	if err := notification.UnmarshalBERTLV(metadata); err != nil {
		return err
	}
	*p = PendingNotification{PendingNotification: tlv, Notification: &notification}
	return nil
}

// InstallationResult decodes the queued signed result just as DownloadProfile
// does. Other notifications return (nil, nil). A card-reported installation
// failure returns both the result and a *LoadBoundProfilePackageError.
func (p PendingNotification) InstallationResult() (*LoadBoundProfilePackageResponse, error) {
	raw := p.PendingNotification
	if raw == nil {
		return nil, ErrUnexpectedTag
	}
	if raw.Tag.Equal(bertlv.Universal.Constructed(16)) {
		return nil, nil
	}
	var result LoadBoundProfilePackageResponse
	if err := result.UnmarshalBERTLV(raw); err != nil {
		return nil, err
	}
	return &result, result.Valid()
}
