package lpa

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

type deletionCard struct {
	sgp22.Transmitter
	operations []sgp22.ProfileOperation
	result     sgp22.ProfileOperationResult
}

func (card *deletionCard) Transmit(ctx context.Context, request bertlv.Marshaler, response bertlv.Unmarshaler) error {
	switch req := request.(type) {
	case *sgp22.ProfileOperationRequest:
		card.operations = append(card.operations, req.Operation)
		return response.UnmarshalBERTLV(children(constructed(uint64(req.Operation)), value(primitive(0), []byte{byte(card.result)})))
	default:
		return fmt.Errorf("unexpected operation %T", request)
	}
}

func TestDeleteSendsOnlyRequestedOperation(t *testing.T) {
	card := &deletionCard{}
	client := Client{APDU: card}
	if err := client.DeleteProfile(t.Context(), make(sgp22.ICCID, 10)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(card.operations, []sgp22.ProfileOperation{sgp22.DeleteProfile}) {
		t.Fatalf("operations=%v", card.operations)
	}
}

func TestDeleteReturnsCardStateError(t *testing.T) {
	card := &deletionCard{result: sgp22.ProfileOperationResultProfileNotInDisabledState}
	client := Client{APDU: card}
	err := client.DeleteProfile(t.Context(), sgp22.ISDPAID{0xa0, 0, 0, 0, 1})
	var cardErr *sgp22.ProfileOperationError
	if !errors.As(err, &cardErr) || cardErr.Result != card.result || !slices.Equal(card.operations, []sgp22.ProfileOperation{sgp22.DeleteProfile}) {
		t.Fatalf("operations=%v err=%v", card.operations, err)
	}
}
