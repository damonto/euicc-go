package sgp22

import (
	"errors"
	"testing"
)

func TestPolicyUsesFirstMatchingRulePerPPR(t *testing.T) {
	owner := OperatorId{PLMN: []byte{0x42, 0xf6, 0x18}, GID1: []byte{1}}
	wildcard := OperatorId{PLMN: []byte{0xee, 0xee, 0xee}, GID1: []byte{}, GID2: []byte{}}
	one := ProfilePolicyRules{DisablingNotAllowed: true}
	both := ProfilePolicyRules{DisablingNotAllowed: true, DeletionNotAllowed: true}
	rat := RulesAuthorisationTable{{Rules: one, Operators: []OperatorId{owner}}, {Rules: both, Operators: []OperatorId{wildcard}, ConsentRequired: true}}
	if strong, err := rat.Authorise(one, owner); err != nil || strong {
		t.Fatalf("PPR1 = %v, %v", strong, err)
	}
	if strong, err := rat.Authorise(both, owner); err != nil || !strong {
		t.Fatalf("both PPRs = %v, %v", strong, err)
	}
	rat[1].Operators[0].GID1 = nil
	if _, err := rat.Authorise(both, owner); !errors.Is(err, ErrPolicyNotAllowed) {
		t.Fatalf("omitted GID1 = %v", err)
	}
}
