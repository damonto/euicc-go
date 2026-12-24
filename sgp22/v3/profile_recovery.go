package sgp22

import (
	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
	"github.com/damonto/euicc-go/sgp22"
)

// VerifyProfileRecoveryRequest asks the old eUICC to verify the response
// granting recovery of its deleted Profile (§5.7.29).
type VerifyProfileRecoveryRequest struct {
	Signed4    *bertlv.TLV
	Signature4 *bertlv.TLV
}

func (r *VerifyProfileRecoveryRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	if r.Signed4 == nil || !r.Signed4.Tag.Equal(bertlv.Universal.Constructed(16)) ||
		r.Signature4 == nil || !r.Signature4.Tag.Equal(bertlv.Application.Primitive(55)) || len(r.Signature4.Value) != 64 {
		return nil, sgp22.ErrUnexpectedTag
	}
	return bertlv.NewChildren(bertlv.ContextSpecific.Constructed(98), r.Signed4, r.Signature4), nil
}

func (*VerifyProfileRecoveryRequest) CardResponse() *VerifyProfileRecoveryResponse {
	return new(VerifyProfileRecoveryResponse)
}

type VerifyProfileRecoveryResponse struct{ code int }

func (r *VerifyProfileRecoveryResponse) UnmarshalBERTLV(t *bertlv.TLV) error {
	if t == nil || !t.Tag.Equal(bertlv.ContextSpecific.Constructed(98)) || len(t.Children) != 1 || t.Children[0] == nil {
		return sgp22.ErrUnexpectedTag
	}
	c := t.Children[0]
	switch {
	case c.Tag.Equal(bertlv.ContextSpecific.Primitive(0)) && len(c.Value) == 0:
		r.code = 0
	case c.Tag.Equal(bertlv.ContextSpecific.Primitive(1)):
		if err := c.UnmarshalValue(primitive.UnmarshalInt(&r.code)); err != nil {
			return err
		}
		if r.code <= 0 {
			return sgp22.ErrUnexpectedTag
		}
	default:
		return sgp22.ErrUnexpectedTag
	}
	return nil
}

func (r *VerifyProfileRecoveryResponse) Valid() error {
	if r.code != 0 {
		return &sgp22.CardOperationError{Operation: bertlv.ContextSpecific.Constructed(98), Code: r.code}
	}
	return nil
}
