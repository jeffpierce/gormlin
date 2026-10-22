package dag

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// effectiveAttemptTx is the one source-selection authority used by reconcile,
// dependency admission, and explicit retry. Empty observation means that no
// currently qualified lifecycle source exists for this exact retained child.
func (s *Store) effectiveAttemptTx(ctx context.Context, tx *ledger.WriteTx, producer *conversation.WorkProducer, runID, taskID, attemptID seam.OpaqueID) (seam.ChildResultObservation, error) {
	all, err := s.qualifiedAttemptObservationsTx(ctx, tx, producer, runID, taskID, attemptID)
	if err != nil {
		return seam.ChildResultObservation{}, err
	}
	best := seam.ChildResultObservation{}
	for _, obs := range all {
		ok, err := s.effectiveSourceTx(ctx, tx, string(obs.ChildWorkOriginID), obs)
		if err != nil {
			return seam.ChildResultObservation{}, err
		}
		if !ok {
			continue
		}
		if preferredObservation(best, obs) {
			best = obs
		}
	}
	return best, nil
}

func (s *Store) qualifiedAttemptObservationsTx(ctx context.Context, tx *ledger.WriteTx, producer *conversation.WorkProducer, runID, taskID, attemptID seam.OpaqueID) ([]seam.ChildResultObservation, error) {
	var origin, raw string
	var kind, originKind, resource, principal, standing, parent string
	var runPrincipal, runStanding, runConversation string
	if err := tx.QueryRow(ctx, "SELECT principal_id,parent_standing_agent_id,parent_conversation_id FROM dag_runs WHERE run_id=?", string(runID)).Scan(&runPrincipal, &runStanding, &runConversation); err != nil {
		return nil, err
	}
	err := tx.QueryRow(ctx, `SELECT a.work_origin_id,o.result_json,o.producer_kind,e.origin_kind,o.resource_id,o.principal_id,o.standing_agent_id,o.producer_conversation_id FROM dag_attempts a JOIN work_origins o ON o.work_origin_id=a.work_origin_id JOIN work_execution_enrollments e ON e.work_origin_id=o.work_origin_id WHERE a.attempt_id=? AND a.task_id=? AND a.run_id=?`, string(attemptID), string(taskID), string(runID)).Scan(&origin, &raw, &kind, &originKind, &resource, &principal, &standing, &parent)
	if err != nil {
		return nil, err
	}
	if kind != "dag.run" || originKind != "child" || resource != string(runID) || principal != runPrincipal || standing != runStanding || parent != runConversation {
		return nil, invalid("origin_scope", "The child origin is outside this DAG attempt")
	}
	var admission seam.ChildAdmission
	if err = json.Unmarshal([]byte(raw), &admission); err != nil || admission.WorkOriginID != seam.OpaqueID(origin) || admission.Producer.Kind != "dag.run" || admission.Producer.ResourceID != runID || admission.Producer.PrincipalID != seam.OpaqueID(runPrincipal) || admission.Producer.StandingAgentID != seam.OpaqueID(runStanding) || admission.Producer.ConversationID != seam.OpaqueID(runConversation) {
		return nil, invalid("origin_receipt", "The retained child admission is inconsistent")
	}
	if admission.Upstream == nil || admission.Upstream.RunID != runID || admission.Upstream.TaskID != taskID || admission.Upstream.AttemptID != attemptID {
		return nil, invalid("upstream_scope", "The child upstream tuple does not name this attempt")
	}
	rows, err := tx.Query(ctx, "SELECT result_id FROM child_result_observations WHERE child_work_origin_id=? AND producer_key=(SELECT producer_key FROM work_origins WHERE work_origin_id=?) ORDER BY result_sequence", origin, origin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.ChildResultObservation{}
	for rows.Next() {
		var id seam.OpaqueID
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		obs, e := s.conversations.ReadChildResultTx(ctx, tx, producer, id)
		if e != nil {
			return nil, e
		}
		ok, e := s.qualifiesSourceTx(ctx, tx, origin, obs)
		if e != nil {
			return nil, e
		}
		if ok {
			out = append(out, obs)
		}
	}
	return out, rows.Err()
}

func (s *Store) qualifiesSourceTx(ctx context.Context, tx conversation.StoreBoundWorkInvocationReader, origin string, obs seam.ChildResultObservation) (bool, error) {
	switch obs.Source.Kind {
	case "provider_result", "recovered_completion", "recovery_retirement", "native_local_abandon", "ordinary_local_abandon", "operator_work_stop":
		_, found, err := readDAGInvocationTx(ctx, s.conversations, tx, seam.OpaqueID(origin), obs.Source.OperationID)
		return found, err
	case "unadmitted_stop":
		var operation string
		err := tx.QueryRow(ctx, "SELECT operation_id FROM work_invocations WHERE work_origin_id=?", origin).Scan(&operation)
		if err == nil {
			return false, nil
		}
		if err != sql.ErrNoRows {
			return false, err
		}
		return true, nil
	case "admission_decision":
		var decisionCount int
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM work_dispatch_decisions WHERE work_origin_id=? AND command_id=?", origin, string(obs.Source.DecisionCommandID)).Scan(&decisionCount); err != nil {
			return false, err
		}
		if decisionCount != 1 {
			return false, nil
		}
		return true, nil
	default:
		return false, nil
	}
}

func (s *Store) effectiveSourceTx(ctx context.Context, tx conversation.StoreBoundWorkInvocationReader, origin string, obs seam.ChildResultObservation) (bool, error) {
	if obs.Source.Kind != "admission_decision" {
		latest, found, err := readDAGInvocationTx(ctx, s.conversations, tx, seam.OpaqueID(origin), "")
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
	var invocation string
	err := tx.QueryRow(ctx, "SELECT operation_id FROM work_invocations WHERE work_origin_id=?", origin).Scan(&invocation)
	if err == nil {
		return false, nil
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	var plan string
	err = tx.QueryRow(ctx, "SELECT command_id FROM work_execution_plans WHERE work_origin_id=? ORDER BY sequence DESC LIMIT 1", origin).Scan(&plan)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return plan == string(obs.Source.DecisionCommandID), nil
}

func (s *Store) invocationOperationTx(ctx context.Context, tx *ledger.WriteTx, origin seam.OpaqueID) (string, error) {
	latest, found, err := readDAGInvocationTx(ctx, s.conversations, tx, origin, "")
	if err != nil || !found {
		return "", err
	}
	return string(latest.Invocation.Accepted.OperationID), nil
}
