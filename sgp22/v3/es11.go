package sgp22

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"unicode/utf8"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
)

// VerifySmdsResponseRequest passes the original signed list to the eUICC.
type VerifySmdsResponseRequest struct{ Signed2, Signature2 *bertlv.TLV }

func (r *VerifySmdsResponseRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	if r.Signed2 == nil || r.Signature2 == nil {
		return nil, sgp22.ErrUnexpectedTag
	}
	return bertlv.NewChildren(bertlv.ContextSpecific.Constructed(69), r.Signed2, r.Signature2), nil
}
func (*VerifySmdsResponseRequest) CardResponse() *VerifySmdsResponseResult {
	return new(VerifySmdsResponseResult)
}

type VerifySmdsResponseResult struct{ code int }

func (r *VerifySmdsResponseResult) UnmarshalBERTLV(t *bertlv.TLV) error {
	if t == nil || !t.Tag.Equal(bertlv.ContextSpecific.Constructed(69)) || len(t.Children) != 1 {
		return sgp22.ErrUnexpectedTag
	}
	child := t.Children[0]
	switch {
	case child.Tag.Equal(bertlv.ContextSpecific.Primitive(0)) && len(child.Value) == 0:
		r.code = 0
		return nil
	case child.Tag.Equal(bertlv.ContextSpecific.Primitive(1)):
		if err := child.UnmarshalValue(primitive.UnmarshalInt(&r.code)); err != nil {
			return err
		}
		if r.code == 0 {
			return sgp22.ErrUnexpectedTag
		}
		return nil
	default:
		return sgp22.ErrUnexpectedTag
	}
}
func (r *VerifySmdsResponseResult) Valid() error {
	if r.code != 0 {
		return &sgp22.CardOperationError{Operation: bertlv.ContextSpecific.Constructed(69), Code: r.code}
	}
	return nil
}

// DecodeEventList is used only after the eUICC verifies the signature and transaction.
func DecodeEventList(signed *bertlv.TLV) ([]sgp22.EventEntry, error) {
	list := signed.Select(bertlv.ContextSpecific.Constructed(0), bertlv.ContextSpecific.Constructed(1))
	if list == nil {
		return nil, sgp22.ErrUnexpectedTag
	}
	entries := make([]sgp22.EventEntry, 0, len(list.Children))
	for _, record := range list.Children {
		if !record.Tag.Equal(bertlv.Universal.Constructed(16)) || len(record.Children) < 3 {
			return nil, sgp22.ErrUnexpectedTag
		}
		id, addr, typ := record.Children[0], record.Children[1], record.Children[2]
		if !id.Tag.Equal(bertlv.Universal.Primitive(12)) || !addr.Tag.Equal(id.Tag) || !typ.Tag.Equal(bertlv.Universal.Primitive(2)) || !utf8.Valid(id.Value) || len(id.Value) == 0 {
			return nil, sgp22.ErrUnexpectedTag
		}
		event := sgp22.EventEntry{EventID: string(id.Value), Address: string(addr.Value)}
		if err := typ.UnmarshalValue(primitive.UnmarshalInt(&event.EventType)); err != nil {
			return nil, err
		}
		if event.EventType != sgp22.EventDownload && event.EventType != sgp22.EventRPM {
			return nil, errors.New("unsupported SM-DS event type")
		}
		if err := decodeEventFields(&event, record.Children[3:]); err != nil {
			return nil, err
		}
		entries = append(entries, event)
	}
	return entries, nil
}

func decodeEventFields(e *sgp22.EventEntry, fields []*bertlv.TLV) error {
	seen := make(map[string]bool)
	for _, field := range fields {
		key := string(field.Tag)
		if seen[key] {
			return sgp22.ErrUnexpectedTag
		}
		seen[key] = true
		switch {
		case field.Tag.Equal(bertlv.Universal.Constructed(16)):
			if len(field.Children) == 0 {
				return sgp22.ErrUnexpectedTag
			}
			for _, hash := range field.Children {
				if !hash.Tag.Equal(bertlv.Universal.Primitive(4)) || len(hash.Value) != sha256.Size {
					return sgp22.ErrUnexpectedTag
				}
				e.HashedICCIDs = append(e.HashedICCIDs, bytes.Clone(hash.Value))
			}
		case field.Tag.Equal(bertlv.Universal.Primitive(4)):
			if len(e.HashedICCIDs) == 0 || len(field.Value) < 8 || len(field.Value) > 16 {
				return sgp22.ErrUnexpectedTag
			}
			e.Salt = bytes.Clone(field.Value)
		case field.Tag.Equal(bertlv.ContextSpecific.Primitive(17)):
			if !utf8.Valid(field.Value) || utf8.RuneCount(field.Value) > 32 {
				return sgp22.ErrUnexpectedTag
			}
			e.ServiceProviderName = string(field.Value)
		case field.Tag.Equal(sgp22.TagProfileOwner):
			e.OperatorID = new(sgp22.OperatorId)
			if err := e.OperatorID.UnmarshalBERTLV(field); err != nil {
				return err
			}
		}
	}
	return nil
}
