package lpa

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/damonto/euicc-go/sgp22"
	sgp22v3 "github.com/damonto/euicc-go/sgp22/v3"
)

type rspSession struct {
	cardCaps, serverCaps sgp22.CapabilityBits
	client               *Client
	address              *url.URL
	id                   []byte
}

func (session rspSession) cancel(ctx context.Context, reason sgp22.CancelSessionReason, cause error) error {
	if session.serverCaps == nil && reason != sgp22v3.CancelSessionReasonSessionAborted && reason > sgp22.CancelSessionReasonLoadBppExecutionError {
		reason = sgp22.CancelSessionReasonUndefined
	}
	cleanup, cancel := cleanupContext(ctx)
	defer cancel()
	signed, err := sgp22.InvokeAPDU(cleanup, session.client.APDU, &sgp22.CancelSessionRequest{TransactionID: session.id, Reason: reason})
	if err != nil {
		return errors.Join(cause, fmt.Errorf("cancel card session: %w", err))
	}
	// §3.0.2 step 3: report sessionAborted only to a server that opted in.
	if reason == sgp22v3.CancelSessionReasonSessionAborted && !session.serverCaps.Has(sgp22v3.ServerCancelForSessionAborted) {
		return cause
	}
	if _, err := sgp22.InvokeHTTP(cleanup, session.client.HTTP, session.address, signed); err != nil {
		return errors.Join(cause, fmt.Errorf("report cancelled session: %w", err))
	}
	return cause
}
