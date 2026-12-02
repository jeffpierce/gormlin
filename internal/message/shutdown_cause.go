package message

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// hostShutdownCause names a cancellation that Gormlin's own shutdown caused,
// as opposed to one an operator or an agent asked for. The authority marks
// every running operation it cancels at shutdown (requestShutdownCancellation),
// and an explicit Cancel clears that mark. The cause is kept on the recorded
// result so a reader of the child's result (a DAG task, a goal) can tell a
// cut-off from a Stop: a cut-off child is interrupted and can be started again,
// a stopped one is cancelled (conversation.resolveProviderResult).
func (a *Authority) hostShutdownCause(op *opState, outcome seam.Outcome, cause *seam.UnderlyingCause, log *slog.Logger) *seam.UnderlyingCause {
	if outcome != seam.OutcomeCancelled {
		return cause
	}
	a.mu.Lock()
	shutdown := op.shutdownCancellation
	a.mu.Unlock()
	if !shutdown || (cause != nil && cause.Type != "execution_cancelled") {
		return cause
	}
	log.Debug("message: operation cut off by host shutdown", "decision_point", "shutdown", "receipt", true,
		"cause_type", seam.HostShutdownCauseType, "effect", "recorded as cancelled with the host_shutdown cause; a child result built from it is interrupted, not cancelled")
	return &seam.UnderlyingCause{Source: "internal/message", Type: seam.HostShutdownCauseType,
		Message: "Gormlin shut down while this operation was running"}
}

// hostShutdownContextCause is the context cause shutdown cancels a running
// operation with: a cancellation whose underlying cause is host_shutdown. It
// still is context.Canceled to errors.Is, as the plain cancel it replaces was.
func hostShutdownContextCause() error {
	return fmt.Errorf("%w: %w", context.Canceled, seam.TypedError{Code: seam.CodeCancelled, Phase: seam.PhaseCancellation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
		Message:         "Gormlin shut down while this operation was running",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: seam.HostShutdownCauseType}})
}

// authorityClosedFailure is the refusal of a send that arrives while the
// authority is shutting down. Nothing is misconfigured and nothing was sent,
// so it asks no operator to act: the send can be made again after restart.
// The wire code stays the one this refusal always carried; ERR-CANCELLED would
// read as the person's own Stop in the GUI, and no shutdown code exists yet.
func authorityClosedFailure() seam.TypedError {
	return seam.TypedError{Code: seam.CodePolicyUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
		Message: "Gormlin is shutting down. Send again after it restarts.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: seam.HostShutdownCauseType,
			Message: "the message authority stopped admitting sends"}}
}
