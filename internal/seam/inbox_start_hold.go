package seam

import (
	"context"
	"fmt"
)

// InboxStartHold is an in-process host capability for one exact ordered batch.
// It is never accepted from page or provider JSON.
type InboxStartHold interface {
	BindOperation(OpaqueID) error
	MarkPossibleEffect(OpaqueID) error
	ReleaseBeforeEffect() error
	MarkUncertain(OpaqueID) error
	TransferAccepted(OpaqueID) error
}

type InboxStartHoldStore interface {
	ReserveInboxStart(context.Context, SendCommand) (context.Context, InboxStartHold, error)
}

// InboxStartAdmissionUnsettledError identifies the original GUI operation
// whose admission may have entered but is not yet safe to dispatch.
type InboxStartAdmissionUnsettledError struct {
	OperationID OpaqueID
	Cause       error
}

func (e *InboxStartAdmissionUnsettledError) Error() string {
	return fmt.Sprintf("inbox admission for operation %s is unsettled: %v", e.OperationID, e.Cause)
}

func (e *InboxStartAdmissionUnsettledError) Unwrap() error { return e.Cause }
