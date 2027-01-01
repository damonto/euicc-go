package lpa

import (
	"context"
	"errors"
	"time"

	"github.com/damonto/euicc-go/driver"
	"github.com/damonto/euicc-go/sgp22"
	"github.com/damonto/wwan-go/apdu"
)

var ErrStateUncertain = errors.New("card operation outcome uncertain; check card state and pending notifications")

func cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
}

func cardWriteError(err error) error {
	if err == nil || errors.Is(err, ErrStateUncertain) {
		return err
	}
	if errors.Is(err, driver.ErrResponseIncomplete) {
		return errors.Join(ErrStateUncertain, err)
	}
	var cardErr *sgp22.CardOperationError
	var profileErr *sgp22.ProfileOperationError
	var status apdu.StatusError
	if errors.Is(err, driver.ErrCommandNotSent) || errors.As(err, &cardErr) || errors.As(err, &profileErr) || errors.As(err, &status) {
		return err
	}
	return errors.Join(ErrStateUncertain, err)
}

func invokeCardWrite[R sgp22.CardResponse](ctx context.Context, tx sgp22.Transmitter, req sgp22.CardRequest[R]) (R, error) {
	response := req.CardResponse()
	if err := ctx.Err(); err != nil {
		return response, errors.Join(driver.ErrCommandNotSent, err)
	}
	if err := tx.Transmit(ctx, req, response); err != nil {
		return response, cardWriteError(err)
	}
	return response, response.Valid()
}
