package dag

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An attempt is ADMITTED when its child is retained and its first turn handed
// over (attempt_admitted). The provider only accepts that turn later, and
// nothing in this package told the two apart: a first turn that never reached
// a provider left the attempt "pending" with no operation, no result and no
// hold for hours (gormlin_bugs 94), so the parent's inbox never fired.
//
// An attempt that is admitted, current, and still has no accepted operation,
// invocation or result after dispatchStallAfter is held with the reason
// dispatch_stalled. The run's envelope then reads held with a cause (and the
// alert toast says so) once nothing else in the run is live, and the task can
// be retried or cancelled by the parent or the operator. If the child does
// start late, the next reconcile pass clears the stall by itself.
//
// Three minutes: a first turn is accepted within seconds when it is going to
// be (the worktree is provisioned before admission, so that time is not in this
// clock), and a late start recovers on its own, so a premature flag costs one
// warning, while a long bound is the 9.5 hours the bug measured.
const reasonDispatchStalled = "dispatch_stalled"

var dispatchStallAfter = 3 * time.Minute

// dispatchUnstarted reports whether o shows an admitted, current attempt that
// the conversation side has never run, cancelled or stopped.
func dispatchUnstarted(r *runDoc, t *taskDoc, a *attemptDoc, o observed) bool {
	return t.Current == a.ID && a.WorkOriginID != "" && a.AdmissionPending == nil && !a.AdmissionAborted &&
		!a.CancelRequested && !r.StopRequested && !activeHold(r, a.ID) &&
		len(a.Results) == 0 && len(o.observations) == 0 && o.latest.ResultID == "" && o.operation == "" && !o.invoked
}

// admittedAt is when the attempt's dispatch clock started: the recorded
// admission, or for a run saved before that was recorded its creation.
func admittedAt(a *attemptDoc) time.Time {
	if at := parseTime(a.AdmittedAt); !at.IsZero() {
		return at
	}
	return parseTime(a.CreatedAt)
}

// observeDispatchStall decides the stall for one attempt on the run copy. It
// reports handled when the attempt stays stalled, so the caller must not
// recompute its state as pending, and changed when it edited the run.
func (s *Store) observeDispatchStall(log *slog.Logger, r *runDoc, t *taskDoc, a *attemptDoc, o observed) (handled, changed bool) {
	if t.Current != a.ID {
		return false, false
	}
	if a.Reason == reasonDispatchStalled {
		started := o.operation != "" || o.invoked || len(o.observations) > 0 || o.latest.ResultID != "" || len(a.Results) > 0
		if !started {
			return true, false // still unstarted (or being cancelled): stays stalled until something is observed
		}
		a.Reason = ""
		if t.Reason == reasonDispatchStalled {
			t.Reason = ""
		}
		if o.operation != "" || o.invoked { // a result alone (a cancel, say) is not a late start
			r.appendLog("dispatch_recovered", string(t.ID), string(a.ID), "child started after dispatch_stalled", "")
			log.Info("DAG attempt dispatch recovered", "module", "dag", "run_id", r.RunID, "task_id", t.ID, "attempt_id", a.ID, "operation_id", o.operation,
				"cause", "an operation or invocation was observed after the stall", "effect", "stall cleared; state follows the observed attempt")
		}
		return false, true
	}
	if t.State != "pending" || !dispatchUnstarted(r, t, a, o) {
		return false, false
	}
	started := admittedAt(a)
	if started.IsZero() || time.Since(started) < dispatchStallAfter {
		return false, false
	}
	waited := time.Since(started).Round(time.Second)
	a.State, a.Reason = "held", reasonDispatchStalled
	t.State, t.Reason = "held", reasonDispatchStalled
	r.appendLog("dispatch_stalled", string(t.ID), string(a.ID), "no accepted provider operation after "+waited.String(), "")
	var child seam.OpaqueID
	if a.Admission != nil {
		child = a.Admission.Child.ConversationID
	}
	log.Warn("DAG attempt dispatch stalled", "module", "dag", "run_id", r.RunID, "task_id", t.ID, "attempt_id", a.ID, "work_origin_id", a.WorkOriginID,
		"child_conversation_id", child, "waited", waited.String(), "threshold", dispatchStallAfter.String(), "cause", "no_provider_operation_accepted",
		"effect", "attempt and task held as dispatch_stalled; retry it to start a new attempt or cancel it; a late start clears the stall")
	return true, true
}
