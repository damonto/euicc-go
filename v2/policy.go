package sgp22

import (
	"bytes"
	"errors"
	"slices"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/bertlv/primitive"
)

type GetRATRequest struct{}

func (*GetRATRequest) MarshalBERTLV() (*bertlv.TLV, error) {
	return bertlv.NewChildren(bertlv.ContextSpecific.Constructed(67)), nil
}

func (*GetRATRequest) CardResponse() *RulesAuthorisationTable { return new(RulesAuthorisationTable) }

type ProfilePolicyRules struct {
	UpdateControl       bool
	DisablingNotAllowed bool
	DeletionNotAllowed  bool
}

func (p *ProfilePolicyRules) UnmarshalBinary(data []byte) error {
	var bits []bool
	if err := primitive.UnmarshalBitString(&bits).UnmarshalBinary(data); err != nil {
		return err
	}

	for _, set := range bits[min(3, len(bits)):] {
		if set {
			return ErrPolicyNotAllowed
		}
	}
	*p = ProfilePolicyRules{}
	if len(bits) > 0 {
		p.UpdateControl = bits[0]
	}
	if len(bits) > 1 {
		p.DisablingNotAllowed = bits[1]
	}
	if len(bits) > 2 {
		p.DeletionNotAllowed = bits[2]
	}
	return nil
}

type PolicyAuthorisation struct {
	Rules           ProfilePolicyRules
	Operators       []OperatorId
	ConsentRequired bool
}

type RulesAuthorisationTable []PolicyAuthorisation

func (*RulesAuthorisationTable) Valid() error { return nil }
func (t *RulesAuthorisationTable) UnmarshalBERTLV(root *bertlv.TLV) error {
	if root == nil || !root.Tag.Equal(bertlv.ContextSpecific.Constructed(67)) {
		return ErrUnexpectedTag
	}
	list := root.First(bertlv.ContextSpecific.Constructed(0))
	if list == nil {
		return ErrUnexpectedTag
	}
	var rules RulesAuthorisationTable
	for _, entry := range list.Children {
		if entry == nil || !entry.Tag.Equal(bertlv.Universal.Constructed(16)) {
			return ErrUnexpectedTag
		}
		var rule PolicyAuthorisation
		if err := entry.First(bertlv.ContextSpecific.Primitive(0)).UnmarshalValue(&rule.Rules); err != nil {
			return err
		}
		owners := entry.First(bertlv.ContextSpecific.Constructed(1))
		if owners == nil {
			return ErrUnexpectedTag
		}
		for _, owner := range owners.Children {
			if owner == nil || !owner.Tag.Equal(bertlv.Universal.Constructed(16)) {
				return ErrUnexpectedTag
			}
			var id OperatorId
			if err := id.unmarshalFields(owner); err != nil {
				return err
			}
			rule.Operators = append(rule.Operators, id)
		}
		var flags []bool
		if err := entry.First(bertlv.ContextSpecific.Primitive(2)).UnmarshalValue(primitive.UnmarshalBitString(&flags)); err != nil {
			return err
		}
		rule.ConsentRequired = len(flags) > 0 && flags[0]
		rules = append(rules, rule)
	}
	*t = rules
	return nil
}

func matchesGID(pattern, actual []byte) bool {
	if pattern == nil {
		return actual == nil
	}
	return len(pattern) == 0 || bytes.Equal(pattern, actual)
}

func (pattern OperatorId) matches(owner OperatorId) bool {
	if len(owner.PLMN) != 3 || len(pattern.PLMN) != 3 {
		return false
	}
	for i, b := range pattern.PLMN {
		for _, mask := range []byte{0xf0, 0x0f} {
			if b&mask != 0xee&mask && b&mask != owner.PLMN[i]&mask {
				return false
			}
		}
	}
	return matchesGID(pattern.GID1, owner.GID1) && matchesGID(pattern.GID2, owner.GID2)
}

var ErrPolicyNotAllowed = errors.New("profile policy not allowed")

// Authorise evaluates each requested PPR against the first matching RAT entry.
func (t RulesAuthorisationTable) Authorise(p ProfilePolicyRules, owner OperatorId) (bool, error) {
	remaining := p
	consentRequired := false
	for _, entry := range t {
		if !slices.ContainsFunc(entry.Operators, func(pattern OperatorId) bool { return pattern.matches(owner) }) {
			continue
		}
		if remaining.DisablingNotAllowed && entry.Rules.DisablingNotAllowed {
			remaining.DisablingNotAllowed = false
			consentRequired = consentRequired || entry.ConsentRequired
		}
		if remaining.DeletionNotAllowed && entry.Rules.DeletionNotAllowed {
			remaining.DeletionNotAllowed = false
			consentRequired = consentRequired || entry.ConsentRequired
		}
		if !remaining.DisablingNotAllowed && !remaining.DeletionNotAllowed {
			break
		}
	}
	if remaining.DisablingNotAllowed || remaining.DeletionNotAllowed {
		return false, ErrPolicyNotAllowed
	}
	return consentRequired, nil
}
