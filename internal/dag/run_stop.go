package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateTaskControlShape(cmd seam.DAGTaskCommand) error {
	return nil
}

// stopRun fences the run: nothing new is admitted, every task with no live
// attempt is cancelled at once, and every live attempt gets a cancel request.
// A run with no live attempt left ends here. The live workers were already
// asked to stop (dagcontrol acts first); this is the saved record, so it takes
// no activation lock and no revision. A repeat is a success: already_stopping
// while attempts are still live, already_terminal once the run is over. A child
// published in the instant between the two is still reached by the saved
// cancel request (queueAttemptCancel).
func (s *Store) stopRun(_ context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	var notices []func()
	defer s.flushControlNotices(&notices)
	receiptID := seam.NewOpaqueID()
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: receiptID, RunID: cmd.RunID, Disposition: "stop_requested"}
	var cancelled, discarded int
	var runState string
	err := s.mutateRun(cmd.RunID, true, func(r *runDoc) error {
		if cmd.Endpoint.PrincipalID != "" {
			if err := qualifyRunPrincipal(r.Principal, cmd.Endpoint.PrincipalID); err != nil {
				return err
			}
		}
		runState = r.State
		nonterminal := 0
		for _, t := range r.Tasks {
			if t.QueuedRetry != nil {
				discardQueuedRetry(r, t, cmd.CommandID, receiptID, "run_stopped")
				discarded++
			}
			if t.State != "completed" && t.State != "failed" && t.State != "cancelled" {
				nonterminal++
			}
		}
		switch {
		case discarded == 0 && (r.State == "completed" || r.State == "failed" || r.State == "cancelled" || nonterminal == 0):
			out.Disposition = "already_terminal"
			return errNoChange
		case r.StopRequested && discarded == 0:
			out.Disposition = "already_stopping"
			return errNoChange
		}
		r.StopRequested = true
		queueRunStopCancels(r)
		cancelled = len(settleStoppedTasks(r))
		refreshRunState(r)
		runState = r.State
		l := r.appendLog("run_stop_requested", "", "", "run_stop_fence", "")
		r.StopSequence = l.Sequence
		l.CommandID, l.ReceiptID = string(cmd.CommandID), string(receiptID)
		r.touch()
		return nil
	}, &notices)
	out.Revision = s.catalogRevision()
	if err != nil {
		cause := diagnosticCause(err)
		notices = append(notices, func() {
			s.log.Warn("DAG run Stop not recorded", "module", "dag", "run_id", cmd.RunID, "command_id", cmd.CommandID, "cause", cause,
				"effect", "live attempts were already asked to stop; the saved fence can be repeated")
		})
		return seam.DAGMutation{}, err
	}
	notices = append(notices, func() {
		s.log.Info("DAG run Stop admitted", "module", "dag", "receipt", true, "run_id", out.RunID, "command_id", out.CommandID, "disposition", out.Disposition,
			"tasks_cancelled", cancelled, "queued_retries_discarded", discarded, "run_state", runState)
	})
	return out, nil
}

// queueRunStopCancels requests cancellation of every current attempt that
// still has work running. A held attempt with nothing running gets none.
func queueRunStopCancels(r *runDoc) {
	for _, t := range r.Tasks {
		a := r.currentAttempt(t)
		if a == nil || a.State == "completed" || a.State == "failed" || a.State == "cancelled" || a.State == string(seam.OutcomeInterrupted) || heldWithoutWork(r, a) {
			continue
		}
		queueAttemptCancel(r, t, a)
	}
}

// Reservations without an origin have no executable effect to cancel yet.
// Retain queues the same attempt if child identity arrives after the fence.
func queueAttemptCancel(r *runDoc, t *taskDoc, a *attemptDoc) {
	a.CancelRequested = true
	if a.WorkOriginID == "" {
		return
	}
	for _, c := range r.Cancels {
		if c.AttemptID == a.ID {
			return
		}
	}
	r.Cancels = append(r.Cancels, &cancelDoc{CommandID: seam.NewOpaqueID(), TaskID: t.ID, AttemptID: a.ID, WorkOriginID: a.WorkOriginID, CreatedAt: now()})
}
