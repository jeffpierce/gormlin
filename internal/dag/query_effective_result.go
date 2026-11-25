package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Project the existing lifecycle source selection onto retained references.
// This read neither captures a source nor changes an attempt's observed state.
// It talks to the conversation store, so callers must not hold the registry.
// Every task gets one debug line naming the record read and why a result was
// or was not found, so an empty Result cell explains itself.
func (s *Store) effectiveResultID(ctx context.Context, id seam.WorkProducerIdentity, task seam.DAGTaskSnapshot) (seam.OpaqueID, error) {
	log := func(attempt seam.OpaqueID, found seam.OpaqueID, cause string, refs int) {
		s.log.Debug("jobs task result resolved", "module", "jobs", "run_id", id.ResourceID, "task_id", task.TaskID, "attempt_id", attempt,
			"record", "jobs/dag/"+string(id.ResourceID)+".json attempts[].results", "refs", refs, "result_id", found, "outcome", resultOutcome(found), "cause", cause)
	}
	for _, attempt := range task.Attempts {
		if attempt.AttemptID != task.CurrentAttemptID {
			continue
		}
		if len(attempt.Results) == 0 {
			log(attempt.AttemptID, "", "attempt_has_no_result_refs", 0)
			return "", nil
		}
		if attempt.WorkOriginID == "" {
			log(attempt.AttemptID, "", "attempt_has_no_work_origin", len(attempt.Results))
			return "", nil
		}
		best := seam.ChildResultObservation{}
		for _, ref := range attempt.Results {
			observation := seam.ChildResultObservation{ResultID: ref.ResultID, ReceiptID: ref.ReceiptID,
				ResultSequence: ref.Sequence, Source: ref.Source, Outcome: ref.Outcome, ChildWorkOriginID: attempt.WorkOriginID}
			qualified, err := s.qualifiesSource(ctx, id, attempt.WorkOriginID, observation)
			if err != nil {
				return "", err
			}
			if !qualified {
				s.log.Debug("jobs result source not qualified", "module", "jobs", "run_id", id.ResourceID, "task_id", task.TaskID, "result_id", ref.ResultID,
					"source_kind", ref.Source.Kind, "source_operation_id", ref.Source.OperationID, "cause", "source_invocation_not_found")
				continue
			}
			effective, err := s.effectiveSource(ctx, id, attempt.WorkOriginID, observation)
			if err != nil {
				return "", err
			}
			if !effective {
				cause, causeErr := s.notEffectiveCause(ctx, ref.Source.Kind, attempt.WorkOriginID, observation)
				if causeErr != nil {
					return "", causeErr
				}
				s.log.Debug("jobs result source not effective", "module", "jobs", "run_id", id.ResourceID, "task_id", task.TaskID, "result_id", ref.ResultID,
					"source_kind", ref.Source.Kind, "source_operation_id", ref.Source.OperationID, "cause", cause)
				continue
			}
			if preferredObservation(best, observation) {
				best = observation
			}
		}
		if best.ResultID == "" {
			log(attempt.AttemptID, "", "no_ref_qualified_and_effective", len(attempt.Results))
			return "", nil
		}
		if string(best.Outcome) != string(attempt.State) {
			log(attempt.AttemptID, "", "result_outcome_"+string(best.Outcome)+"_differs_from_attempt_state_"+string(attempt.State), len(attempt.Results))
			return "", nil
		}
		log(attempt.AttemptID, best.ResultID, "effective_result_selected", len(attempt.Results))
		return best.ResultID, nil
	}
	log("", "", "current_attempt_not_in_task", len(task.Attempts))
	return "", nil
}

func resultOutcome(found seam.OpaqueID) string {
	if found == "" {
		return "missing"
	}
	return "found"
}

func (s *Store) notEffectiveCause(ctx context.Context, kind string, origin seam.OpaqueID, obs seam.ChildResultObservation) (string, error) {
	leftBehind, err := s.invocationsLeftBehind(origin)
	if err != nil {
		return "", err
	}
	if leftBehind {
		closeout, err := s.leftBehindRolloverCloseout(ctx, obs)
		if err != nil {
			return "", err
		}
		if closeout {
			return "rollover_closeout_successor_result_not_retained", nil
		}
	}
	return "superseded_by_later_invocation", nil
}
