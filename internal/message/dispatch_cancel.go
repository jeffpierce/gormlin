package message

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordCancelledBeforeStart handles the queued cancel boundary before any
// credential resolution or adapter work begins (rule C1).
func (a *Authority) recordCancelledBeforeStart(job *dispatchJob, op *opState, timing seam.Timing, log *slog.Logger) bool {
	a.mu.Lock()
	cancelledBeforeStart := op.cancelRequested
	cancellationCause := op.cancellationCause
	a.mu.Unlock()
	if cancelledBeforeStart {
		log.Info("message: cancelled before dispatch start", "decision_point", "cancellation",
			"decision", "cancelled_before_start", "cause", cancellationCause)
		typedErr := a.classifier.Classify(context.Background(), seam.ClassificationEvidence{
			Phase: seam.PhaseCancellation, Outcome: seam.OutcomeCancelled,
		})
		if cancellationCause != "" {
			typedErr.UnderlyingCause = seam.UnderlyingCause{Source: "internal/message", Type: "operation_cancelled", Message: string(cancellationCause)}
		}
		stamp(&timing)
		a.recordNonCompleted(job, nil, nil, seam.DispatchOutcome{}, typedErr, timing, nil, "", log)
		return true
	}
	return false
}
