package sgp22

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

// SGP.22 §5.7.29: the implicit CHOICE arms encode a NULL and an INTEGER.
func TestVerifyProfileRecoveryChoice(t *testing.T) {
	for _, tc := range []struct {
		wire string
		code int
		bad  bool
	}{
		{"bf62028000", 0, false}, {"bf6203810102", 2, false},
		{"bf6203810104", 4, false}, {"bf6203810105", 5, false},
		{"bf6203800100", 0, true}, {"bf60028000", 0, true},
		{"bf620480008000", 0, true}, {"bf6203810100", 0, true},
	} {
		t.Run(tc.wire, func(t *testing.T) {
			b, err := hex.DecodeString(tc.wire)
			if err != nil {
				t.Fatal(err)
			}
			var wire bertlv.TLV
			if err := wire.UnmarshalBinary(b); err != nil {
				t.Fatal(err)
			}
			var r VerifyProfileRecoveryResponse
			if err := r.UnmarshalBERTLV(&wire); (err != nil) != tc.bad {
				t.Fatalf("UnmarshalBERTLV = %v", err)
			}
			if tc.bad {
				return
			}
			err = r.Valid()
			var failure *sgp22.CardOperationError
			if tc.code != 0 && (!errors.As(err, &failure) || failure.Code != tc.code) || tc.code == 0 && err != nil {
				t.Fatalf("Valid = %v", err)
			}
		})
	}
}
