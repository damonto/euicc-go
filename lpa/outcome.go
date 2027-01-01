package lpa

import (
	"errors"
	"fmt"

	"github.com/damonto/euicc-go/sgp22"
)

// ProfileResult retains the signed receipts from a download, recovery, or discovery event.
// Installed is true for a successful receipt matching this transaction and recipient.
// RPMRequested records whether the download server announced follow-up RPM.
type ProfileResult struct {
	Installed    bool
	Installation *sgp22.LoadBoundProfilePackageResponse
	RPMRequested bool
	RPM          []RPMResult
	Events       []sgp22.EventEntry
}

func (r *ProfileResult) ISDPAID() sgp22.ISDPAID {
	if r == nil || !r.Installed || r.Installation == nil {
		return nil
	}
	return r.Installation.ISDPAID()
}

// OperationError reports independent failures after a card operation. Each
// non-nil field retains its underlying cause for errors.Is and errors.As.
type OperationError struct {
	Execution       error
	Notification    error
	FollowupRPM     error
	RecoveryCleanup error
}

func (e *OperationError) Unwrap() []error {
	var failures []error
	if e.Execution != nil {
		failures = append(failures, e.Execution)
	}
	for _, stage := range [...]struct{ kind, cause error }{
		{ErrNotificationPending, e.Notification},
		{ErrFollowupRPM, e.FollowupRPM},
		{ErrRecoveryCleanup, e.RecoveryCleanup},
	} {
		if stage.cause != nil {
			failures = append(failures, fmt.Errorf("%w: %w", stage.kind, stage.cause))
		}
	}
	return failures
}

func (e *OperationError) Error() string {
	if err := errors.Join(e.Unwrap()...); err != nil {
		return err.Error()
	}
	return ""
}

func (e OperationError) err() error {
	if e.Execution == nil && e.Notification == nil && e.FollowupRPM == nil && e.RecoveryCleanup == nil {
		return nil
	}
	return &e
}

// WithoutNotification returns the failures that remain after successful notification delivery.
func (e OperationError) WithoutNotification() error {
	e.Notification = nil
	return e.err()
}

func operationErrors(err error) OperationError {
	if failure, ok := err.(*OperationError); ok {
		return *failure
	}
	return OperationError{Execution: err}
}
