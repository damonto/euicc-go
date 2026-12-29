package sgp22_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
	sgp22v2 "github.com/damonto/euicc-go/sgp22/v2"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

func TestAuthenticateServerResponseByEdition(t *testing.T) {
	old := new(sgp22v2.AuthenticateServerRequest).CardResponse()
	current := new(sgp22v3.AuthenticateServerRequest).CardResponse()
	for _, tc := range []struct {
		name   string
		req    sgp22.CardResponse
		stored **bertlv.TLV
	}{
		{"v2", old, &old.Response},
		{"v3", current, &current.Response},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, tag := range []byte{0x81, 0x02} {
				var reply bertlv.TLV
				if err := reply.UnmarshalBinary([]byte{0xbf, 0x38, 9, 0xa1, 7, 0x80, 2, 1, 2, tag, 1, byte(sgp22.AuthenticateErrorCodeInvalidSignature)}); err != nil {
					t.Fatal(err)
				}
				if err := tc.req.UnmarshalBERTLV(&reply); err != nil || *tc.stored != &reply {
					t.Fatalf("received response: %v", err)
				}
				err := tc.req.Valid()
				if tag != 0x02 {
					if !errors.Is(err, sgp22.ErrUnexpectedTag) {
						t.Fatalf("unexpected error tag %x: %v", tag, err)
					}
					continue
				}
				var failure *sgp22.AuthenticateResponseError
				if !errors.As(err, &failure) || !bytes.Equal(failure.TransactionID, []byte{1, 2}) || failure.ErrorCode != sgp22.AuthenticateErrorCodeInvalidSignature {
					t.Fatalf("error tag %x: %v", tag, err)
				}
			}
			for _, choice := range []*bertlv.TLV{
				bertlv.NewChildren(bertlv.ContextSpecific.Constructed(0)),
				bertlv.NewChildren(bertlv.ContextSpecific.Constructed(1), bertlv.NewValue(bertlv.ContextSpecific.Primitive(0), nil)),
			} {
				reply := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(56), choice)
				if err := tc.req.UnmarshalBERTLV(reply); err != nil {
					t.Fatal(err)
				}
				if err := tc.req.Valid(); !errors.Is(err, sgp22.ErrUnexpectedTag) {
					t.Fatalf("incomplete choice: %v", err)
				}
			}
			if err := tc.req.UnmarshalBERTLV(bertlv.NewChildren(bertlv.ContextSpecific.Constructed(55))); !errors.Is(err, sgp22.ErrUnexpectedTag) {
				t.Fatalf("unexpected outer tag: %v", err)
			}
		})
	}
}

func TestCancelSessionCardError(t *testing.T) {
	req := sgp22.ES9CancelSessionRequest{TransactionID: sgp22.HexString{1}}
	reply := bertlv.NewChildren(bertlv.ContextSpecific.Constructed(65), bertlv.NewValue(bertlv.ContextSpecific.Primitive(1), []byte{5}))
	if err := req.UnmarshalBERTLV(reply); err != nil {
		t.Fatal(err)
	}
	var cardErr *sgp22.CardOperationError
	if err := req.Valid(); !errors.As(err, &cardErr) || cardErr.Code != 5 {
		t.Fatalf("cancel response: %v", err)
	}
}
