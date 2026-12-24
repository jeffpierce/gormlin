package dag

import "github.com/jeffpierce/gormlin/internal/seam"

// Why a task is cancelled without waiting on an attempt's outcome.
const (
	reasonStoppedBeforeAdmission   = "run_stopped_before_admission"
	reasonStoppedAfterInterruption = "run_stopped_after_interruption"
	reasonStoppedWhileHeld         = "run_stopped_while_held"
	reasonCancelledWhileHeld       = "cancelled_while_held"
)

// heldWithoutWork reports whether an attempt is held with nothing running for
// it: its child turn ended with a held result (a ceiling, a policy or the goal
// kept the request from being sent) and no worker is parked on an operator
// question. A Stop or cancel has no work to reach, so its task settles at once.
func heldWithoutWork(r *runDoc, a *attemptDoc) bool {
	return a != nil && a.State == string(seam.OutcomeHeld) && a.AdmissionPending == nil &&
		hasOutcome(a, string(seam.OutcomeHeld)) && !activeHold(r, a.ID)
}

// settledWhileHeld reports whether a task was cancelled while its attempt was
// held with nothing running. The attempt keeps its held result, so a later
// read of that result must not put the task back to held.
func settledWhileHeld(t *taskDoc) bool {
	return t.State == "cancelled" && (t.Reason == reasonStoppedWhileHeld || t.Reason == reasonCancelledWhileHeld)
}

// settledByStop reports whether the task is cancelled on a stopped run, or was
// cancelled by a Stop after its attempt ended. It stays cancelled when a retry
// of another task reopens the run, until it is retried itself, so a later read
// of its attempt's result does not put it back.
func settledByStop(r *runDoc, t *taskDoc) bool {
	return t.State == "cancelled" && (r.StopRequested || t.Reason == reasonStoppedAfterInterruption || t.Reason == reasonStoppedBeforeAdmission)
}

// stoppedTaskReason says why a task of a stopped run is cancelled now, or ""
// while its live attempt still owes an outcome. A task that never started, or
// whose attempt ended or is held with nothing running, has nothing to wait on.
func stoppedTaskReason(r *runDoc, t *taskDoc) string {
	if t.State == "completed" || t.State == "failed" || t.State == "cancelled" {
		return ""
	}
	if t.Current == "" {
		return reasonStoppedBeforeAdmission
	}
	a := r.currentAttempt(t)
	switch {
	case t.State == string(seam.OutcomeInterrupted) || (a != nil && terminalAttempt(a.State)):
		return reasonStoppedAfterInterruption
	case heldWithoutWork(r, a):
		return reasonStoppedWhileHeld
	}
	return ""
}

// settleStoppedTasks cancels every task of a stopped run that has no live
// attempt, so the run ends as soon as its last live attempt reports. The
// historical attempt outcome is retained unchanged; only the task and its
// pending escalation are settled. It returns the cancelled tasks' reasons.
func settleStoppedTasks(r *runDoc) []string {
	if !r.StopRequested {
		return nil
	}
	var reasons []string
	for _, t := range r.Tasks {
		if t.QueuedRetry != nil {
			continue // This request was accepted against the saved Stop.
		}
		reason := stoppedTaskReason(r, t)
		if reason == "" {
			continue
		}
		t.State, t.Reason, t.Pending, t.MergeConflict = "cancelled", reason, nil, nil
		t.endWorktreeHold()
		r.appendLog("task_cancelled", string(t.ID), string(t.Current), reason, "")
		reasons = append(reasons, reason)
	}
	return reasons
}
