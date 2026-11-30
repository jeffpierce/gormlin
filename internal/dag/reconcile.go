package dag

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// observed is what the conversation side currently says about one attempt. It
// is gathered from a private copy of the run so no conversation call runs
// under the registry mutex.
type observed struct {
	task, attempt seam.OpaqueID
	observations  []seam.ChildResultObservation
	latest        seam.ChildResultObservation
	operation     string
	invoked       bool
}

// Reconcile brings a run's attempts, holds, task readiness and state in line
// with the qualified child results the conversation side has produced.
func (s *Store) Reconcile(ctx context.Context, runID seam.OpaqueID) error {
	if err := s.RecoverAdmissions(ctx, runID); err != nil {
		return err
	}
	producer, identity, err := s.OpenWorkProducer(ctx, s.lifetime, runID)
	if err != nil {
		return err
	}
	run, err := s.copyRun(runID)
	if err != nil {
		return err
	}
	var seen []observed
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if a.WorkOriginID == "" || a.AdmissionPending != nil {
				continue
			}
			o := observed{task: t.ID, attempt: a.ID}
			if o.observations, err = s.qualifiedAttemptObservations(ctx, producer, run, t.ID, a.ID); err != nil {
				return err
			}
			if o.latest, err = s.effectiveAttempt(ctx, producer, run, t.ID, a.ID); err != nil {
				return err
			}
			if o.operation, err = s.invocationOperation(ctx, identity, a.WorkOriginID); err != nil {
				return err
			}
			if o.latest.ResultID == "" && t.Current == a.ID {
				if o.invoked, err = s.joinOriginHasInvocation(ctx, a.WorkOriginID); err != nil {
					return err
				}
			}
			seen = append(seen, o)
		}
	}
	if err = s.commitReconciled(ctx, runID, seen); err != nil {
		return err
	}
	s.armUnstartedAttempts(run, seen)
	s.armTransientRetries(runID)
	if err := s.offerFinishedWorktrees(ctx, runID); err != nil {
		return err
	}
	return s.cleanupTerminalRun(ctx, runID)
}

// applyObserved records new results and the attempt's state on r.
func (s *Store) applyObserved(r *runDoc, o observed) bool {
	return s.applyObservedWithLogger(s.log, r, o)
}

func (s *Store) applyObservedWithLogger(log *slog.Logger, r *runDoc, o observed) bool {
	t, a := r.attempt(o.attempt)
	if a == nil {
		return false
	}
	changed := false
	known := map[seam.OpaqueID]bool{}
	for _, res := range a.Results {
		known[res.ResultID] = true
	}
	for _, obs := range o.observations {
		if known[obs.ResultID] {
			continue
		}
		a.Results = append(a.Results, resultDoc{ResultID: obs.ResultID, ReceiptID: obs.ReceiptID, Sequence: obs.ResultSequence, Source: obs.Source,
			Outcome: string(obs.Outcome), ObservedAt: obs.SourceObservedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")})
		known[obs.ResultID] = true
		changed = true
	}
	if o.operation != a.OperationID {
		a.OperationID = o.operation
		changed = true
	}
	current := t.Current == a.ID && t.QueuedRetry == nil && !settledByStop(r, t) && !settledWhileHeld(t)
	if current {
		if handled, stallChanged := s.observeDispatchStall(log, r, t, a, o); handled || stallChanged {
			if handled {
				return changed || stallChanged
			}
			changed = true
		}
	}
	if o.latest.ResultID != "" {
		state := string(o.latest.Outcome)
		if state != a.State {
			reason := resultReason(o.latest)
			a.State, a.Reason = state, reason
			if current && (state != string(seam.OutcomeFailed) || !s.waitOnTransientFailure(log, r, t, a, o.latest, reason)) {
				t.State, t.Reason = state, reason
			}
			r.appendLog("attempt_reconciled", string(t.ID), string(a.ID), reason, o.latest.Outcome)
			log.Info("DAG attempt reconciliation prepared", "module", "dag", "run_id", r.RunID, "task_id", t.ID, "attempt_id", a.ID, "state", state, "reason", reason, "source", o.latest.Source.Kind, "effect", "transition prepared; run persistence follows")
			changed = true
		}
		return changed
	}
	if n := len(a.Results); n > 0 && len(o.observations) == 0 && !o.invoked {
		// In-process results end with the host. When this process has seen
		// nothing of the attempt and it has not been invoked again, its own
		// retained results record how it ended, so a run from an earlier
		// process keeps its outcome instead of being re-derived as pending.
		state := a.Results[n-1].Outcome
		waiting := t.waitingToRetry() // its failed attempt is the cause of the wait, not the task's end
		if state != a.State || (current && !waiting && state != t.State) {
			a.State = state
			if current && !waiting {
				t.State = state
			}
			changed = true
		}
		return changed
	}
	if !current {
		return changed
	}
	if activeHold(r, a.ID) {
		holdChanged := false
		if !terminalAttempt(a.State) && (a.State != "held" || a.Reason != "operator_wait") {
			a.State, a.Reason = "held", "operator_wait"
			holdChanged = true
		}
		if !terminalAttempt(t.State) && (t.State != "held" || t.Reason != "operator_wait") {
			t.State, t.Reason = "held", "operator_wait"
			holdChanged = true
		}
		if holdChanged {
			changed = true
			log.Info("DAG worker hold transition prepared", "module", "dag", "run_id", r.RunID,
				"run_revision", r.Revision, "task_id", t.ID, "attempt_id", a.ID, "operation_id", a.OperationID,
				"config_revision", a.ConfigRevision, "task_state", t.State, "attempt_state", a.State,
				"reason", "operator_wait", "effect", "transition prepared; run persistence follows")
		}
		return changed
	}
	state := "pending"
	if o.invoked {
		state = "running"
	}
	if a.Reason == "operator_wait" || t.Reason == "operator_wait" || a.State != state {
		a.State, t.State = state, state
		if a.Reason == "operator_wait" {
			a.Reason = ""
		}
		if t.Reason == "operator_wait" {
			t.Reason = ""
		}
		changed = true
	}
	return changed
}

// settleHolds closes active holds whose attempt reached a terminal result.
// It never manufactures an outcome from a dead worker.
func settleHolds(r *runDoc, seen []observed) bool {
	changed := false
	for _, h := range r.Holds {
		if h.State != holdOpen && h.State != holdRuled && h.State != holdCancel {
			continue
		}
		for _, o := range seen {
			if o.attempt != h.AttemptID || o.latest.ResultID == "" {
				continue
			}
			state := string(o.latest.Outcome)
			if !terminalAttempt(state) {
				continue
			}
			h.State, h.UpdatedAt = state, now()
			h.Generation++
			r.appendLog("worker_hold_settled", string(h.TaskID), string(h.AttemptID), state, "")
			changed = true
		}
	}
	return changed
}

// refreshReadyTasks readies pending tasks whose parents all completed with a
// completed result.
func refreshReadyTasks(r *runDoc) bool {
	if r.StopRequested {
		return false
	}
	changed := false
	for _, t := range r.Tasks {
		if t.State != "pending" || t.Current != "" {
			continue
		}
		parents := map[seam.OpaqueID]bool{}
		for _, e := range r.Edges {
			if e.Child == t.ID {
				parents[e.Parent] = true
			}
		}
		settled := 0
		for p := range parents {
			pt := r.task(p)
			if pt == nil || pt.State != "completed" {
				continue
			}
			if a := r.currentAttempt(pt); a != nil && hasOutcome(a, string(seam.OutcomeCompleted)) {
				settled++
			}
		}
		if len(parents) > 0 && settled == len(parents) {
			t.State, t.Reason = "ready", ""
			r.appendLog("task_ready", string(t.ID), "", "dependencies_settled", "")
			changed = true
		}
	}
	return changed
}

func hasOutcome(a *attemptDoc, outcome string) bool {
	for _, res := range a.Results {
		if res.Outcome == outcome {
			return true
		}
	}
	return false
}

// refreshRunState derives the run state from its tasks.
func refreshRunState(r *runDoc) bool {
	var total, done, failed, cancelled, blocked, readyRunning, pendingAttempt int
	for _, t := range r.Tasks {
		total++
		switch {
		case (t.QueuedRetry != nil && t.QueuedRetry.Blocked != "") || t.Reason == reasonRetryChildUnconfirmed:
			blocked++
		case t.QueuedRetry != nil:
			pendingAttempt++
		case t.State == "completed":
			done++
		case t.State == "failed":
			failed++
		case t.State == "cancelled":
			cancelled++
		case t.State == "running" || t.State == "ready":
			readyRunning++
		case t.State == "pending" && t.Current != "":
			pendingAttempt++
		case t.State == "pending" || t.State == "held" || t.State == string(seam.OutcomeInterrupted):
			blocked++
		}
	}
	state := "running"
	if total > 0 && done == total {
		state = "completed"
	} else if total > 0 && done+failed+cancelled == total {
		if failed > 0 {
			state = "failed"
		} else {
			state = "cancelled"
		}
	} else if blocked > 0 && readyRunning == 0 && pendingAttempt == 0 && !r.StopRequested {
		// A stopped run is never held: nothing in it waits on the operator.
		// It is stopping until its last live attempt reports, then it ends.
		state = "held"
	} else if failed > 0 && readyRunning == 0 && pendingAttempt == 0 && blocked == 0 {
		state = "failed"
	}
	if r.State == state {
		return false
	}
	r.State = state
	return true
}
