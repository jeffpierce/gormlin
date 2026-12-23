package dag

import (
	"fmt"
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
// invocation or result after dispatchStallAfter is LOGGED once at WARN ("DAG
// attempt dispatch stalled"), and the parent gets one notice (hold_wake.go). The
// task stays pending and the run state is untouched, because the condition clears by itself
// when the child starts late and a held task or run would ask a person to rule on
// something that needs no ruling. A retry replaces the stalled attempt and
// cancels its child (stopStalledPredecessor). A run saved by an older build with
// the task held as dispatch_stalled is healed the same way: a late start clears it.
//
// Three minutes: a first turn is accepted within seconds when it is going to
// be (the worktree is provisioned before admission, so that time is not in this
// clock). Only time in which Gormlin ran counts (stallClock): an attempt that
// was cut off by a restart is settled by the first passes after it.
const reasonDispatchStalled = "dispatch_stalled"

var dispatchStallAfter = 3 * time.Minute

// dispatchUnstarted reports whether o shows an admitted, current attempt that
// the conversation side has never run, cancelled or stopped.
func dispatchUnstarted(r *runDoc, t *taskDoc, a *attemptDoc, o observed) bool {
	return t.Current == a.ID && a.WorkOriginID != "" && a.AdmissionPending == nil && !a.AdmissionAborted &&
		!a.CancelRequested && !r.StopRequested && !activeHold(r, a.ID) &&
		len(a.Results) == 0 && len(o.observations) == 0 && o.latest.ResultID == "" && o.operation == "" && !o.invoked
}

// admittedAt is when the attempt was admitted: the recorded
// admission, or for a run saved before that was recorded its creation.
func admittedAt(a *attemptDoc) time.Time {
	if at := parseTime(a.AdmittedAt); !at.IsZero() {
		return at
	}
	return parseTime(a.CreatedAt)
}

// stallClock is when the wait for a start began that this process can count:
// the admission, or this process's own start when Gormlin was closed since.
func (s *Store) stallClock(a *attemptDoc) time.Time {
	at := admittedAt(a)
	if !at.IsZero() && at.Before(s.started) {
		return s.started
	}
	return at
}

// observeDispatchStall decides the stall for one attempt on the run copy. It
// reports handled when a stall saved by an older build stays, so the caller must
// not recompute its state as pending, and changed when it edited the run (to
// clear such an old stall, or to owe the parent the notice of a new one).
func (s *Store) observeDispatchStall(log *slog.Logger, r *runDoc, t *taskDoc, a *attemptDoc, o observed) (handled, changed bool) {
	if t.Current != a.ID {
		return false, false
	}
	if a.Reason == reasonDispatchStalled {
		started := o.operation != "" || o.invoked || len(o.observations) > 0 || o.latest.ResultID != "" || len(a.Results) > 0
		if !started {
			return true, false // still unstarted (or being cancelled): stays as an older build saved it until something is observed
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
	started := s.stallClock(a)
	if started.IsZero() || time.Since(started) < dispatchStallAfter {
		return false, false
	}
	waited := time.Since(started).Round(time.Second)
	owed := r.oweNotice(seam.DAGNoticeStalled, t, a.ID, int64(a.Ordinal), fmt.Sprintf("attempt %d was admitted and has not started after %s: no provider operation exists for it. "+
		"It stays pending and can still start by itself.\n\nActions, if you do not want to wait: retry replaces this attempt. cancel ends it.", a.Ordinal, waited))
	if !s.stall.markWarned(a.ID) {
		return false, owed
	}
	var child seam.OpaqueID
	if a.Admission != nil {
		child = a.Admission.Child.ConversationID
	}
	log.Warn("DAG attempt dispatch stalled", "module", "dag", "run_id", r.RunID, "task_id", t.ID, "attempt_id", a.ID, "work_origin_id", a.WorkOriginID,
		"child_conversation_id", child, "waited", waited.String(), "threshold", dispatchStallAfter.String(), "cause", "no_provider_operation_accepted",
		"effect", "the parent is told once; the task stays pending and a late start needs nothing, retry replaces the attempt and cancels the stalled child")
	return false, owed
}
