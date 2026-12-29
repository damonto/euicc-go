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
	NotificationEventInstall    NotificationEvent = 0
	NotificationEventEnable     NotificationEvent = 1
	NotificationEventDisable    NotificationEvent = 2
	NotificationEventDelete     NotificationEvent = 3
	NotificationEventRPMEnable  NotificationEvent = 4
	NotificationEventRPMDisable NotificationEvent = 5
	NotificationEventRPMDelete  NotificationEvent = 6
	NotificationEventRPMResult  NotificationEvent = 7
)

func (NotificationEvent) MaxEvent() byte { return byte(NotificationEventDelete) }
func (n *NotificationEvent) UnmarshalBinary(data []byte) error {
	return DecodeNotificationEvent(n, data)
}
func (n NotificationEvent) MarshalBinary() ([]byte, error) { return EncodeNotificationEvent(n) }

// NotificationEventCode identifies a notification bit and the highest bit
// supported by its protocol edition.
type NotificationEventCode interface {
	~byte
	MaxEvent() byte
}

func DecodeNotificationEvent[E NotificationEventCode](n *E, data []byte) error {
	var event E
	events, err := notificationEvents[E](data, event.MaxEvent())
	if err != nil {
		return err
	}
	if len(events) != 1 {
		return errors.New("notification event has multiple bits set")
	}
	*n = events[0]
	return nil
}

func EncodeNotificationEvent[E NotificationEventCode](n E) ([]byte, error) {
	if byte(n) > n.MaxEvent() {
		return nil, errors.New("invalid notification event")
	}
	bits := make([]bool, int(n.MaxEvent())+1)
	bits[n] = true
	return primitive.MarshalNamedBits(bits).MarshalBinary()
}

type NotificationConfiguration struct {
	ProfileManagementOperations []NotificationEvent
	Address                     string
}

type NotificationConfigurationInfo []*NotificationConfiguration

func (n *NotificationConfigurationInfo) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	return n.Decode(tlv, NotificationEventDelete)
}

// Decode reads the notification configuration using the edition's event range.
func (n *NotificationConfigurationInfo) Decode(tlv *bertlv.TLV, maxEvent NotificationEvent) error {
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
		events, err := notificationEvents[NotificationEvent](operation.Value, byte(maxEvent))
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

func notificationEvents[E ~byte](data []byte, maxEvent byte) ([]E, error) {
	var bits []bool
	if err := primitive.UnmarshalBitString(&bits).UnmarshalBinary(data); err != nil {
		return nil, err
	}
	events := make([]E, 0, int(maxEvent)+1)
	for index, bit := range bits {
		if !bit {
			continue
		}
		if index > int(maxEvent) {
			return nil, errors.New("invalid notification event")
		}
		events = append(events, E(index))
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
	return n.Decode(tlv, NotificationEventDelete)
}

// Decode reads metadata with the notification events allowed by the protocol edition.
func (n *NotificationMetadata) Decode(tlv *bertlv.TLV, maxEvent NotificationEvent) error {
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
	event := tlv.First(bertlv.ContextSpecific.Primitive(1))
	if event == nil {
		return ErrUnexpectedTag
	}
	events, err := notificationEvents[NotificationEvent](event.Value, byte(maxEvent))
	if err != nil {
		return err
	}
	if len(events) != 1 {
		return errors.New("notification event has multiple bits set")
	}
	parsed.ProfileManagementOperation = events[0]
	*n = parsed
	return nil
}

type PendingNotification struct {
	PendingNotification *bertlv.TLV
	Notification        *NotificationMetadata
}

func (p *PendingNotification) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	return p.Decode(tlv, NotificationEventDelete)
}

// Decode reads a pending profile notification using the edition's event range.
func (p *PendingNotification) Decode(tlv *bertlv.TLV, maxEvent NotificationEvent) error {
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
	if err := notification.Decode(metadata, maxEvent); err != nil {
		return err
	}
	*p = PendingNotification{PendingNotification: tlv, Notification: &notification}
	return nil
}

func (*NotificationMetadata) Tag() bertlv.Tag { return bertlv.ContextSpecific.Constructed(47) }

// InstallationResult decodes the queued signed result just as DownloadProfile
// does. Other notifications return (nil, nil). A card-reported installation
// failure returns both the result and a *LoadBoundProfilePackageError.
func (p PendingNotification) InstallationResult() (*LoadBoundProfilePackageResponse, error) {
	raw := p.PendingNotification
	if raw == nil {
		return nil, ErrUnexpectedTag
	}
	if raw.Tag.Equal(bertlv.Universal.Constructed(16)) || raw.Tag.Equal(bertlv.ContextSpecific.Constructed(1)) {
		return nil, nil
	}
	var result LoadBoundProfilePackageResponse
	if err := result.Decode(raw, NotificationEventRPMResult); err != nil {
		return nil, err
	}
	return &result, result.Valid()
}
