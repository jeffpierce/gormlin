package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// effectiveAttempt is the one source-selection authority used by reconcile,
// dependency admission, and explicit retry. Empty observation means that no
// currently qualified lifecycle source exists for this exact retained child.
// r is a private copy: this reads the conversation store and must not run
// under the registry mutex.
func (s *Store) effectiveAttempt(ctx context.Context, producer *conversation.WorkProducer, r *runDoc, taskID, attemptID seam.OpaqueID) (seam.ChildResultObservation, error) {
	all, err := s.qualifiedAttemptObservations(ctx, producer, r, taskID, attemptID)
	if err != nil {
		return seam.ChildResultObservation{}, err
	}
	best := seam.ChildResultObservation{}
	for _, obs := range all {
		ok, err := s.effectiveSource(ctx, obs.Producer, obs.ChildWorkOriginID, obs)
		if err != nil {
			return seam.ChildResultObservation{}, err
		}
		if ok && preferredObservation(best, obs) {
			best = obs
		}
	}
	return best, nil
}

func (s *Store) qualifiedAttemptObservations(ctx context.Context, producer *conversation.WorkProducer, r *runDoc, taskID, attemptID seam.OpaqueID) ([]seam.ChildResultObservation, error) {
	t, a := r.attempt(attemptID)
	if a == nil || t.ID != taskID {
		return nil, invalid("attempt_missing", "The DAG attempt does not belong to this task.")
	}
	if a.Admission == nil && (a.AdmissionPending != nil || a.AdmissionAborted) {
		return nil, nil
	}
	ad := a.Admission
	if ad == nil || a.WorkOriginID == "" {
		return nil, invalid("origin_missing", "The DAG attempt has no admitted child origin.")
	}
	if ad.WorkOriginID != a.WorkOriginID {
		return nil, invalid("origin_receipt", "The retained child admission is inconsistent")
	}
	if ad.Upstream == nil || ad.Upstream.RunID != r.RunID || ad.Upstream.TaskID != taskID || ad.Upstream.AttemptID != attemptID {
		return nil, invalid("upstream_scope", "The child upstream tuple does not name this attempt")
	}
	ids, err := s.joinChildResultIDs(ctx, ad.Producer, a.WorkOriginID)
	if err != nil {
		return nil, err
	}
	out := []seam.ChildResultObservation{}
	for _, id := range ids {
		obs, e := s.conversations.ReadChildResult(ctx, producer, id)
		if e != nil {
			return nil, e
		}
		ok, e := s.qualifiesSource(ctx, ad.Producer, a.WorkOriginID, obs)
		if e != nil {
			return nil, e
		}
		if ok {
			out = append(out, obs)
		}
	}
	return out, nil
}

func (s *Store) qualifiesSource(ctx context.Context, id seam.WorkProducerIdentity, origin seam.OpaqueID, obs seam.ChildResultObservation) (bool, error) {
	if _, err := s.conversations.WorkInvocationPresence(origin); err != nil {
		return false, err
	}
	switch obs.Source.Kind {
	case "provider_result", "recovered_completion", "recovery_retirement", "native_local_abandon", "ordinary_local_abandon", "operator_work_stop":
		leftBehind, err := s.invocationsLeftBehind(origin)
		if err != nil {
			return false, err
		}
		if leftBehind {
			return true, nil
		}
		_, found, err := readDAGInvocation(ctx, s.conversations, id, origin, obs.Source.OperationID)
		return found, err
	case "restart_interrupted":
		// The child's assignment job is the retained fact; the invocations of
		// the run that ended are gone with it.
		return true, nil
	case "unadmitted_stop":
		has, err := s.joinOriginHasInvocation(ctx, origin)
		return !has, err
	case "admission_decision":
		return s.joinDecisionRecorded(ctx, origin, string(obs.Source.DecisionCommandID))
	default:
		return false, nil
	}
}

func (s *Store) effectiveSource(ctx context.Context, id seam.WorkProducerIdentity, origin seam.OpaqueID, obs seam.ChildResultObservation) (bool, error) {
	if _, err := s.conversations.WorkInvocationPresence(origin); err != nil {
		return false, err
	}
	if obs.Source.Kind == "restart_interrupted" {
		return true, nil
	}
	if obs.Source.Kind != "admission_decision" {
		leftBehind, err := s.invocationsLeftBehind(origin)
		if err != nil {
			return false, err
		}
		if leftBehind {
			closeout, err := s.leftBehindRolloverCloseout(ctx, obs)
			return !closeout && err == nil, err
		}
		latest, found, err := readDAGInvocation(ctx, s.conversations, id, origin, "")
		if err != nil {
			return false, err
		}
		if !found {
			return obs.Source.Kind == "unadmitted_stop", nil
		}
		if latest.Invocation.Accepted.OperationID != obs.Source.OperationID {
			return false, nil
		}
		// A handoff closeout cannot satisfy dependencies in the gap before its
		// recorded successor is accepted. Historical sources remain readable.
		return latest.Rollover == nil || obs.Outcome != seam.OutcomeCompleted, nil
	}
	has, err := s.joinOriginHasInvocation(ctx, origin)
	if err != nil || has {
		return false, err
	}
	plan, found, err := s.joinLatestPlanCommand(ctx, origin)
	if err != nil || !found {
		return false, err
	}
	return plan == string(obs.Source.DecisionCommandID), nil
}

func (s *Store) invocationOperation(ctx context.Context, id seam.WorkProducerIdentity, origin seam.OpaqueID) (string, error) {
	latest, found, err := readDAGInvocation(ctx, s.conversations, id, origin, "")
	if err != nil || !found {
		return "", err
	}
	return string(latest.Invocation.Accepted.OperationID), nil
}

// invocationsLeftBehind reports that this process holds no invocation of the
// child origin at all: its invocations ran in an earlier boot and are not
// retained across a restart. The result captured in the child's job file is
// then the retained fact, as with restart_interrupted. An origin that has any
// invocation in this process is still checked against it exactly.
func (s *Store) invocationsLeftBehind(origin seam.OpaqueID) (bool, error) {
	has, err := s.conversations.WorkInvocationPresence(origin)
	return !has, err
}

// leftBehindRolloverCloseout applies the live rule to a result whose
// invocation did not survive a restart: a completed closeout of a context
// rollover is a historical handoff, not the task's result, until the
// successor's own result exists. The rollover is read from the successor's
// transcript fact; a rollover that never committed left no record.
func (s *Store) leftBehindRolloverCloseout(ctx context.Context, obs seam.ChildResultObservation) (bool, error) {
	if obs.Outcome != seam.OutcomeCompleted {
		return false, nil
	}
	// The retained result carries the rollover it closed out. Results written
	// before that field existed carry none and keep the committed-rollover
	// check below, which cannot see a rollover that never committed.
	if s.closeoutOf != nil {
		if _, marked := s.closeoutOf(obs.ResultID); marked {
			return true, nil
		}
	} else if _, marked := s.conversations.ChildResultCloseoutRollover(obs.ResultID); marked {
		return true, nil
	}
	if s.hasRollover != nil {
		return s.hasRollover(obs.Source.OperationID), nil
	}
	return s.conversations.OperationHasRollover(ctx, obs.Source.OperationID)
}
