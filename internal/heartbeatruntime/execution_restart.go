package heartbeatruntime

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// restoredExecution reports an occurrence this process reconstructed from the
// schedule's saved record at load. There is no live inbox item to observe and
// no history to re-read: the occurrence's own saved resolution is the record.
// One still open waits for the scheduler to read its item (reconcile).
func restoredExecution(o seam.HeartbeatOccurrence, now time.Time) *seam.HeartbeatExecutionObservation {
	if !heartbeat.RunEnded(o) {
		return executionObservation("unavailable", "inbox_not_read_since_restart", now)
	}
	state, reason := "held", o.HoldReason
	switch o.Resolution {
	case seam.HeartbeatResolutionCompleted:
		state = "completed"
		reason = "saved_result"
	case seam.HeartbeatResolutionFailed:
		state = "failed"
	case seam.HeartbeatResolutionCancelled:
		state = "cancelled"
	case seam.HeartbeatResolutionHeld:
		state = "held"
	case seam.HeartbeatResolutionInterrupted:
		state = "interrupted"
	case seam.HeartbeatResolutionOperatorReleased:
		state = "stopped"
		reason = "operator_released"
	}
	if reason == "" {
		reason = "saved_resolution"
	}
	out := executionObservation(state, reason, now)
	out.ReceiptID = o.ResolutionReferenceID
	return out
}
