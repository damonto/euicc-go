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
	events, err := notificationEvents[E](data)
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

type NotificationConfiguration[E NotificationEventCode] struct {
	ProfileManagementOperations []E
	Address                     string
}

type NotificationConfigurationInfo[E NotificationEventCode] []*NotificationConfiguration[E]

func (n *NotificationConfigurationInfo[E]) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.Equal(TagNotificationConfigurationInfo) {
		return ErrUnexpectedTag
	}
	configs := make(NotificationConfigurationInfo[E], 0, len(tlv.Children))
	for _, child := range tlv.Children {
		if child == nil || !child.Tag.If(bertlv.Universal, bertlv.Constructed, 16) {
			return ErrUnexpectedTag
		}
		operation := child.First(bertlv.ContextSpecific.Primitive(0))
		address := child.First(bertlv.ContextSpecific.Primitive(1))
		if operation == nil || address == nil {
			return ErrUnexpectedTag
		}
		events, err := notificationEvents[E](operation.Value)
		if err != nil {
			return err
		}
		configs = append(configs, &NotificationConfiguration[E]{
			Address:                     string(address.Value),
			ProfileManagementOperations: events,
		})
	}
	*n = configs
	return nil
}

func notificationEvents[E NotificationEventCode](data []byte) ([]E, error) {
	var bits []bool
	if err := primitive.UnmarshalBitString(&bits).UnmarshalBinary(data); err != nil {
		return nil, err
	}
	var event E
	events := make([]E, 0, int(event.MaxEvent())+1)
	for index, bit := range bits {
		if !bit {
			continue
		}
		if index > int(event.MaxEvent()) {
			return nil, errors.New("invalid notification event")
		}
		events = append(events, E(index))
	}
	if len(events) == 0 {
		return nil, errors.New("notification event has no bits set")
	}
	return events, nil
}

type NotificationMetadata[E NotificationEventCode] struct {
	SequenceNumber             SequenceNumber
	ProfileManagementOperation E
	Address                    string
	ICCID                      ICCID
}

func (n *NotificationMetadata[E]) UnmarshalBERTLV(tlv *bertlv.TLV) error {
	if tlv == nil || !tlv.Tag.If(bertlv.ContextSpecific, bertlv.Constructed, 47) {
		return ErrUnexpectedTag
	}
	address := tlv.First(bertlv.Universal.Primitive(12))
	if address == nil {
		return ErrUnexpectedTag
	}
	parsed := NotificationMetadata[E]{Address: string(address.Value)}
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
	if err := DecodeNotificationEvent(&parsed.ProfileManagementOperation, event.Value); err != nil {
		return err
	}
	*n = parsed
	return nil
}

type PendingNotification[E NotificationEventCode] struct {
	PendingNotification *bertlv.TLV
	Notification        *NotificationMetadata[E]
}

func (p *PendingNotification[E]) UnmarshalBERTLV(tlv *bertlv.TLV) error {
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
	var notification NotificationMetadata[E]
	if err := notification.UnmarshalBERTLV(metadata); err != nil {
		return err
	}
	*p = PendingNotification[E]{PendingNotification: tlv, Notification: &notification}
	return nil
}

func (*NotificationMetadata[E]) Tag() bertlv.Tag { return bertlv.ContextSpecific.Constructed(47) }

// InstallationResult decodes the queued signed result just as DownloadProfile
// does. Other notifications return (nil, nil). A card-reported installation
// failure returns both the result and a *LoadBoundProfilePackageError.
func (p PendingNotification[E]) InstallationResult() (*LoadBoundProfilePackageResponse[E], error) {
	raw := p.PendingNotification
	if raw == nil {
		return nil, ErrUnexpectedTag
	}
	if raw.Tag.Equal(bertlv.Universal.Constructed(16)) {
		return nil, nil
	}
	var result LoadBoundProfilePackageResponse[E]
	if err := result.UnmarshalBERTLV(raw); err != nil {
		return nil, err
	}
	return &result, result.Valid()
}
