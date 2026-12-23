package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.TaskSteerOwner = (*Store)(nil)

// SteerTask says whether a steer still reaches the task. A forceful one
// (withdrawnBy) also withdraws the worker's open hold: the correction replaces
// the question, and a hold left open would keep the next turn from starting.
func (s *Store) SteerTask(_ context.Context, origin seam.OpaqueID, withdrawnBy string) (seam.TaskSteer, error) {
	var out seam.TaskSteer
	run, err := s.runOfOrigin(origin)
	if err != nil {
		return out, err
	}
	if run == nil {
		out.Over = "its run no longer exists"
		return out, nil
	}
	_, a := run.attemptByOrigin(origin)
	if out.Over = steerRefusal(run, origin); out.Over != "" || withdrawnBy == "" || openHold(run, a.ID) == nil {
		return out, nil
	}
	err = s.mutate(run.RunID, func(r *runDoc) error {
		out = seam.TaskSteer{Over: steerRefusal(r, origin)}
		t, a := r.attemptByOrigin(origin)
		if out.Over != "" {
			return errNoChange
		}
		h := openHold(r, a.ID)
		if h == nil {
			return errNoChange // answered meanwhile
		}
		h.State, h.UpdatedAt = holdWithdrawn, now()
		h.Generation++
		out.WithdrawnHold = &seam.WithdrawnHold{HoldID: h.ID, Question: h.Question}
		r.touch()
		r.appendLog("worker_hold_withdrawn", string(t.ID), string(a.ID), "withdrawn by a steer from "+withdrawnBy, "")
		return nil
	})
	if err != nil {
		return seam.TaskSteer{}, err
	}
	if hold := out.WithdrawnHold; hold != nil {
		s.log.Info("worker hold withdrawn by a forceful steer", "module", "dag", "receipt", true, "run_id", run.RunID, "attempt_id", a.ID,
			"hold_id", hold.HoldID, "withdrawn_by", withdrawnBy, "effect", "the question is not answered; the steer's text goes to the worker instead")
	}
	return out, nil
}

// steerRefusal is why no turn of the attempt can carry a steer any more.
func steerRefusal(r *runDoc, origin seam.OpaqueID) string {
	t, a := r.attemptByOrigin(origin)
	if a == nil {
		return "its attempt no longer exists"
	}
	_, finished := finishedByWorker(t, a)
	switch {
	case finished && t.Spec.Reviews != "":
		return "the worker already gave its verdict"
	case finished:
		return "the worker already called task_complete"
	case t.Current != a.ID:
		return "a newer attempt replaced this one"
	case terminalAttempt(a.State):
		return "the attempt already ended " + a.State
	case a.CancelRequested || r.StopRequested:
		return "the task is being cancelled"
	}
	return ""
}

func openHold(r *runDoc, attempt seam.OpaqueID) *holdDoc {
	for _, h := range r.Holds {
		if h.AttemptID == attempt && h.State == holdOpen {
			return h
		}
	}
	return nil
}

// withdrawnBySteer reports a question the interrupted turn asked in the moment
// between SteerTask and its end: the steer closes that one too.
func withdrawnBySteer(h *holdDoc, o observed) bool {
	return o.attempt == h.AttemptID && o.open != nil && !o.live && h.State == holdOpen &&
		o.open.TaskTurn.InterruptedBy != "" && h.Operation == string(o.open.Source.OperationID)
}

// lastTurn is the newest saved turn of the attempt and how many turns in a row
// up to it had no successful tool call. A turn a steer ended before it did
// anything neither adds to that count nor resets it.
func lastTurn(earlier []seam.ChildResultObservation) (last *seam.ChildResultObservation, idle int) {
	for i := range earlier {
		turn := earlier[i].TaskTurn
		if turn == nil || earlier[i].Source.Kind != "provider_result" || earlier[i].CloseoutRolloverCommandID != "" {
			continue
		}
		last = &earlier[i]
		if turn.Progress {
			idle = 0
		} else if turn.InterruptedBy == "" {
			idle++
		}
	}
	return last, idle
}
