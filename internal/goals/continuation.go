package goals

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) EvaluateGoalBoundary(ctx context.Context, obs seam.GoalContinuationObservation) (seam.GoalContinuationDecision, error) {
	boundaryKey, boundaryErr := goalBoundaryKey(obs.BoundaryOperationID, obs.BoundaryCommandID)
	if obs.GoalID == "" || boundaryErr != nil {
		return seam.GoalContinuationDecision{}, fmt.Errorf("goals: exact goal and exactly one boundary operation or command are required")
	}
	if obs.ObservedAt.IsZero() {
		obs.ObservedAt = time.Now().UTC()
	}
	digestInput := obs
	digestInput.ObservedAt = time.Time{}
	digestInput.Budgets = append([]seam.GoalBudgetObservation(nil), obs.Budgets...)
	for i := range digestInput.Budgets {
		// Time is observation provenance, not a new continuation cause.
		digestInput.Budgets[i].ObservedAt = time.Time{}
	}
	raw, _ := json.Marshal(digestInput)
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.GoalContinuationDecision{}, err
	}
	defer tx.Rollback()
	var previousDigest, previousJSON string
	// A boundary is one causal event even if progress or a user edit advanced
	// the goal revision before the terminal observer was retried.
	err = tx.QueryRow(ctx, `SELECT request_digest,decision_json FROM goal_continuation_decisions WHERE goal_id=? AND boundary_operation_id=? ORDER BY created_at,decision_id LIMIT 1`, string(obs.GoalID), boundaryKey).Scan(&previousDigest, &previousJSON)
	if err == nil {
		if previousDigest != digest {
			return seam.GoalContinuationDecision{}, fmt.Errorf("goals: continuation boundary was replayed with different evidence")
		}
		var d seam.GoalContinuationDecision
		if err = json.Unmarshal([]byte(previousJSON), &d); err != nil {
			return d, err
		}
		if d.BudgetObservations == nil {
			var previousSpec string
			if err = tx.QueryRow(ctx, `SELECT spec_json FROM goal_revisions WHERE goal_id=? AND revision=?`, string(d.GoalID), d.GoalRevision).Scan(&previousSpec); err != nil {
				return d, fmt.Errorf("goals: continuation revision budget selection unavailable: %w", err)
			}
			if err = normalizeContinuationProjectionSpec(&d, previousSpec); err != nil {
				return d, err
			}
		} else if d.Target.SuccessorLinks == nil {
			d.Target.SuccessorLinks = []seam.GoalTargetSuccessor{}
		}
		return d, nil
	}
	if err != sql.ErrNoRows {
		return seam.GoalContinuationDecision{}, err
	}
	var principal, standing, originalJSON, stateRaw, blockerRaw, specJSON string
	var rev uint64
	err = tx.QueryRow(ctx, `SELECT principal_id,standing_agent_id,original_target_json,state,blocker_json,revision,spec_json FROM goals WHERE goal_id=?`, string(obs.GoalID)).Scan(&principal, &standing, &originalJSON, &stateRaw, &blockerRaw, &rev, &specJSON)
	if err != nil {
		return seam.GoalContinuationDecision{}, err
	}
	// Read lifecycle and specification from the writer's latest state. A
	// caller's revision remains an observation, never a stale-write barrier.
	obs.GoalRevision = rev
	var original seam.ConversationCoordinate
	if err = json.Unmarshal([]byte(originalJSON), &original); err != nil {
		return seam.GoalContinuationDecision{}, err
	}
	target := seam.GoalTarget{PrincipalID: seam.OpaqueID(principal), StandingAgentID: seam.OpaqueID(standing), Original: original, Current: original, SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}
	if s.resolver != nil {
		if resolved, e := s.resolver.ResolveGoalTarget(ctx, target.PrincipalID, target.StandingAgentID, original); e == nil && resolved.PrincipalID == target.PrincipalID && resolved.StandingAgentID == target.StandingAgentID && resolved.Original == original {
			target = resolved
		} else {
			target.ChainState = "unavailable"
			target.ChainReason = "conversation successor chain could not be observed exactly"
		}
	} else {
		target.ChainState = "unavailable"
		target.ChainReason = "conversation successor reader is not composed"
	}
	if target.SuccessorLinks == nil {
		target.SuccessorLinks = []seam.GoalTargetSuccessor{}
	}
	var spec seam.GoalSpec
	if err = json.Unmarshal([]byte(specJSON), &spec); err != nil {
		return seam.GoalContinuationDecision{}, err
	}
	normalized, err := normalizeBudgetObservations(spec.Budgets, obs.Budgets, obs.ObservedAt.UTC())
	if err != nil {
		return seam.GoalContinuationDecision{}, err
	}
	obs.Budgets = normalized
	decision := seam.GoalContinuationDecision{DecisionID: seam.NewOpaqueID(), GoalID: obs.GoalID, GoalRevision: rev, BoundaryOperationID: obs.BoundaryOperationID, BoundaryCommandID: obs.BoundaryCommandID, Outcome: seam.GoalBoundaryContinueReady, Target: target, BudgetObservations: cloneBudgetObservations(obs.Budgets), OutstandingDAGRuns: append([]seam.GoalDAGRunObservation(nil), obs.OutstandingDAGRuns...), RecordedAt: obs.ObservedAt.UTC()}
	var state seam.GoalState = seam.GoalState(stateRaw)
	var blocker *seam.GoalBlocker
	if blockerRaw != "" {
		var b seam.GoalBlocker
		if json.Unmarshal([]byte(blockerRaw), &b) == nil {
			blocker = &b
		}
	}
	if blocker == nil {
		blocker = obs.Blocker
	}
	if state != seam.GoalActive {
		decision.Outcome = seam.GoalBoundaryNotActive
		decision.Reason = string(state)
	} else if target.ChainState == "unavailable" {
		decision.Outcome = seam.GoalBoundaryUnknown
		decision.Reason = "target_chain_unavailable"
		blocker = &seam.GoalBlocker{Kind: "target_chain_unavailable", Cause: target.ChainReason, MissingCoverage: []string{"controlled compaction successor chain"}}
		state = seam.GoalBlocked
	} else if blocker != nil {
		decision.Outcome = seam.GoalBoundaryUnknown
		decision.Reason = blocker.Kind
		state = seam.GoalBlocked
	} else {
		unknown, exhausted := evaluateBudgets(spec.Budgets, obs.Budgets)
		if unknown != "" {
			decision.Outcome = seam.GoalBoundaryUnknown
			decision.Reason = "budget_measurement_unknown"
			blocker = &seam.GoalBlocker{Kind: "budget_measurement_unknown", Cause: "The selected budget cannot be measured with the available evidence.", MissingCoverage: []string{unknown}}
			state = seam.GoalBlocked
		} else if exhausted {
			decision.Outcome = seam.GoalBoundaryNotActive
			decision.Reason = "budget_exhausted"
			state = seam.GoalBudgetExhausted
		} else if len(obs.OutstandingChildWork) > 0 || len(obs.OutstandingDAGRuns) > 0 {
			decision.Outcome = seam.GoalBoundaryAwaitChildren
		} else if len(obs.PendingInboxItemIDs) > 0 {
			decision.Outcome = seam.GoalBoundaryJoinInbox
			decision.ExistingInboxItems = append([]seam.OpaqueID(nil), obs.PendingInboxItemIDs...)
		} else {
			decision.ContinuationCommand = seam.NewOpaqueID()
		}
	}
	for _, b := range obs.Budgets {
		encoded, _ := json.Marshal(b)
		if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO goal_budget_observations(goal_id,budget_id,observed_at,observation_json) VALUES(?,?,?,?)`, string(obs.GoalID), string(b.BudgetID), b.ObservedAt.UTC().Format(time.RFC3339Nano), string(encoded)); err != nil {
			return decision, err
		}
	}
	if state != seam.GoalState(stateRaw) {
		if err = s.recordBoundaryState(ctx, tx, obs, decision, state, blocker); err != nil {
			return decision, err
		}
	}
	encoded, _ := json.Marshal(decision)
	if _, err = tx.Exec(ctx, `INSERT INTO goal_continuation_decisions(decision_id,goal_id,goal_revision,boundary_operation_id,request_digest,decision_json,created_at) VALUES(?,?,?,?,?,?,?)`, string(decision.DecisionID), string(obs.GoalID), obs.GoalRevision, boundaryKey, digest, string(encoded), decision.RecordedAt.Format(time.RFC3339Nano)); err != nil {
		return decision, err
	}
	if err = tx.Commit(); err != nil {
		return decision, err
	}
	s.logEvent("goal continuation boundary observed", "goal_id", obs.GoalID, "goal_revision", rev,
		"decision_id", decision.DecisionID, "boundary_operation_id", obs.BoundaryOperationID,
		"boundary_command_id", obs.BoundaryCommandID, "outcome", decision.Outcome,
		"reason", decision.Reason, "state", state, "pending_inbox_count", len(obs.PendingInboxItemIDs),
		"outstanding_child_count", len(obs.OutstandingChildWork), "outstanding_dag_run_count", len(obs.OutstandingDAGRuns))
	return decision, nil
}

func goalBoundaryKey(operationID, commandID seam.OpaqueID) (string, error) {
	if (operationID == "") == (commandID == "") {
		return "", fmt.Errorf("exactly one boundary id is required")
	}
	if operationID != "" {
		return "operation:" + string(operationID), nil
	}
	return "command:" + string(commandID), nil
}

func (s *Store) recordBoundaryState(ctx context.Context, tx *ledger.WriteTx, obs seam.GoalContinuationObservation, d seam.GoalContinuationDecision, state seam.GoalState, blocker *seam.GoalBlocker) error {
	stamp := d.RecordedAt.Format(time.RFC3339Nano)
	commandID := seam.NewOpaqueID()
	receipt := seam.GoalReceipt{ReceiptID: seam.NewOpaqueID(), CommandID: commandID, GoalID: obs.GoalID, Revision: obs.GoalRevision + 1, State: state, Action: seam.GoalBoundaryAction, Actor: seam.GoalActorSystem, SourceOperation: obs.BoundaryOperationID, SourceCommand: obs.BoundaryCommandID, ObservedGoalRevision: obs.GoalRevision, CreatedAt: d.RecordedAt, Cancellation: "not_requested"}
	blob, _ := json.Marshal(receipt)
	decisionBytes, _ := json.Marshal(obs)
	sum := sha256.Sum256(decisionBytes)
	digest := hex.EncodeToString(sum[:])
	if _, err := tx.Exec(ctx, `INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES(?,?,?,?,?,?)`, string(commandID), digest, string(obs.GoalID), string(receipt.ReceiptID), string(blob), stamp); err != nil {
		return err
	}
	var spec string
	if err := tx.QueryRow(ctx, `SELECT spec_json FROM goals WHERE goal_id=?`, string(obs.GoalID)).Scan(&spec); err != nil {
		return err
	}
	blockerJSON := ""
	if blocker != nil {
		b, _ := json.Marshal(blocker)
		blockerJSON = string(b)
	}
	if _, err := tx.Exec(ctx, `UPDATE goals SET state=?,blocker_json=?,revision=?,updated_at=? WHERE goal_id=?`, string(state), blockerJSON, obs.GoalRevision+1, stamp, string(obs.GoalID)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE goals_meta SET revision=revision+1 WHERE singleton=1`); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO goal_revisions(goal_id,revision,command_id,spec_json,state,created_at) VALUES(?,?,?,?,?,?)`, string(obs.GoalID), obs.GoalRevision+1, string(commandID), spec, string(state), stamp)
	return err
}
