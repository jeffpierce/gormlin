package message

import (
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
	log.Info("message: operation cut off by host shutdown", "decision_point", "shutdown", "receipt", true,
		"cause_type", seam.HostShutdownCauseType, "effect", "recorded as cancelled with the host_shutdown cause; a child result built from it is interrupted, not cancelled")
	return &seam.UnderlyingCause{Source: "internal/message", Type: seam.HostShutdownCauseType,
		Message: "Gormlin shut down while this operation was running"}
}
