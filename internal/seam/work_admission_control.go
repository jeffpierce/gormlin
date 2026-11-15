package seam

import (
	"context"
	"fmt"
)

// WorkStopCause is a host-authored cancellation cause, never provider content.
type WorkStopCause string

const (
	WorkStopOperator WorkStopCause = "operator stopped the turn"
	WorkStopParent   WorkStopCause = "the turn that dispatched it was stopped by the operator"
)

// WorkDispatchAdmissionWithStop is an in-process port. requestStop targets the
// same message operation passed to BeginWorkDispatchWithStop; it is invoked
// without conversation owner locks held.
type WorkDispatchAdmissionWithStop interface {
	BeginWorkDispatchWithStop(context.Context, SendCommand, Accepted, func(context.Context, WorkStopCause) (CancelOutcome, error)) (*Accepted, error)
}

// WorkDispatchAdmissionRetainedStop is an optional host-only handshake. The
// caller reserves ownership before admission and retains the exact message
// operation and provider resources if the admission is unsettled.
type WorkDispatchAdmissionRetainedStop interface {
	BeginWorkDispatchWithRetainedStop(context.Context, SendCommand, Accepted, func(context.Context, WorkStopCause) (CancelOutcome, error)) (*Accepted, error)
	ReleaseRetainedWorkDispatch(OpaqueID)
}

// WorkDispatchAdmissionReconciler retries the same process-owned admission;
// it never authorizes a fresh operation or a new provider acquisition.
type WorkDispatchAdmissionReconciler interface {
	ReconcileWorkDispatch(context.Context, SendCommand, Accepted) error
}

// WorkCommandReplayReadyError means an exact owner committed after Prepare;
// the caller must re-read the replay before selecting a provider.
type WorkCommandReplayReadyError struct{}

func (*WorkCommandReplayReadyError) Error() string {
	return "the original work command is ready to replay"
}

// WorkAdmissionUnsettledError retains the exact process operation when its
// admission may have entered but its eventual durable state is not known.
type WorkAdmissionUnsettledError struct {
	OperationID OpaqueID
	Cause       error
}

func (e *WorkAdmissionUnsettledError) Error() string {
	return fmt.Sprintf("work admission for operation %s is unsettled: %v", e.OperationID, e.Cause)
}

func (e *WorkAdmissionUnsettledError) Unwrap() error { return e.Cause }
