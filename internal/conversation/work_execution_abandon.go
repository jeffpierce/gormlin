package conversation

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordWorkExecutionAbandoned stores the terminal "abandoned" state of enrolled work whose reconcile kept
// failing. The first record of an origin wins (false when one already exists). Once recorded, the origin
// leaves ListWorkExecutions, and ReadWorkExecution and the worker roster show it.
func (s *Store) RecordWorkExecutionAbandoned(rec seam.WorkExecutionAbandoned) bool {
	work.mu.Lock()
	defer work.mu.Unlock()
	if _, exists := work.abandoned[rec.WorkOriginID]; exists {
		return false
	}
	work.abandoned[rec.WorkOriginID] = rec
	return true
}

// WorkExecutionAbandonedOf returns the abandoned record of an origin, if it has one.
func WorkExecutionAbandonedOf(origin seam.OpaqueID) (seam.WorkExecutionAbandoned, bool) {
	work.mu.Lock()
	defer work.mu.Unlock()
	rec, ok := work.abandoned[origin]
	return rec, ok
}

// WorkInvocationCount counts the invocations recorded for an origin; a settled origin is revived when it grows.
func (s *Store) WorkInvocationCount(origin seam.OpaqueID) int {
	work.mu.Lock()
	defer work.mu.Unlock()
	return len(work.invocations[origin])
}

// applyRosterAbandoned marks a roster row whose enrollment was abandoned. The row keeps the child's own state
// (an abandoned enrollment is not the child's outcome), but its reason and error say the executor gave up.
func applyRosterAbandoned(row *seam.WorkerRosterRow) {
	rec, ok := WorkExecutionAbandonedOf(row.WorkOriginID)
	if !ok {
		return
	}
	row.Reason = "enrollment_abandoned"
	if row.Error == nil {
		row.Error = &seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
			Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
			Presentation:    seam.PresentationPolicyHold,
			Message:         fmt.Sprintf("Gormlin stopped retrying this worker's status check after %d failed attempts; last cause: %s", rec.Attempts, rec.LastCause),
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/workexecution", Type: "enrollment_abandoned"}}
	}
}
