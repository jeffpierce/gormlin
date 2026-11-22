package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RuleHoldAsAgent answers a worker's task_hold on behalf of the agent that
// submitted the run. Agents escalate to the operator only the holds they cannot
// handle themselves, so the run's parent agent, calling from its own
// conversation (or a context-rollover successor), may reply to an open hold of
// its own run; the text is what task_hold returns to the worker. Any other
// caller, including the run's workers, is refused with a typed error naming
// the hold, and the hold stays open for the parent agent or the operator
// (Board or Jobs, RuleHold). The ruling is recorded in the run log and the
// debug log with who ruled; the hold is found by its task and attempt.
func (s *Store) RuleHoldAsAgent(ctx context.Context, actor seam.LiveControlActor, runID, taskID, attemptID seam.OpaqueID, text string) (seam.DAGHoldMutation, error) {
	if !validHoldID(runID) || !validHoldID(taskID) || !validHoldID(attemptID) {
		return seam.DAGHoldMutation{}, invalid("hold_command_shape", "A worker-hold ruling needs run_id, task_id and expected_attempt_id from status.")
	}
	if !validHoldText(text, seam.LiveControlMaxTextBytes, true) {
		return seam.DAGHoldMutation{}, invalid("hold_ruling_text_required", "A worker-hold ruling needs text: the answer the worker receives (1 to 4096 bytes). The hold is unchanged.")
	}
	var parent seam.ConversationCoordinate
	var target *seam.DAGHoldSnapshot
	if err := s.read(runID, func(r *runDoc) error {
		parent = r.Parent
		for _, h := range r.Holds {
			if h.TaskID == taskID && h.AttemptID == attemptID && (target == nil || h.Sequence > target.Sequence) {
				snap := s.holdSnapshot(r, h)
				target = &snap
			}
		}
		return nil
	}); err != nil {
		return seam.DAGHoldMutation{}, s.refuseHoldRuling(ctx, runID, taskID, attemptID, "", "run_unavailable", err)
	}
	named := "task " + string(taskID)
	var holdID seam.OpaqueID
	if target != nil {
		holdID = target.HoldID
		named = "hold " + string(holdID) + " of task " + string(taskID)
	}
	accepted, err := s.readAcceptedCaller(ctx, actor)
	if err != nil {
		return seam.DAGHoldMutation{}, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, "caller_unreadable", err)
	}
	isParent, err := s.parentLineageHas(ctx, parent, accepted)
	if err != nil {
		return seam.DAGHoldMutation{}, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, "parent_unreadable", err)
	}
	if !isParent {
		return seam.DAGHoldMutation{}, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, "worker_hold_not_parent",
			held("worker_hold_not_parent", "Only the agent that started this run, from its own conversation, or the operator in Board or Jobs may rule on a worker's hold; "+named+
				" is not yours to answer. The hold is unchanged and waits for one of them."))
	}
	if target == nil {
		return seam.DAGHoldMutation{}, s.refuseHoldRuling(ctx, runID, taskID, attemptID, "", "worker_hold_missing",
			invalid("worker_hold_missing", "No worker hold is recorded for "+named+" at that attempt; read status for the run's holds."))
	}
	m, err := s.ruleHold(ctx, seam.DAGHoldRulingCommand{CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), RunID: runID, TaskID: taskID,
		ExpectedAttemptID: attemptID, HoldID: holdID, ExpectedHoldGeneration: target.Generation, Action: "reply", Reply: text}, rulerParentAgent)
	if err != nil {
		return m, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, "rule_failed", err)
	}
	if m.Error != nil {
		return m, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, diagnosticCause(m.Error), *m.Error)
	}
	s.log.Info("DAG worker hold ruled by agent", "module", "dag", "receipt", true, "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "hold_id", holdID,
		"hold_generation", m.HoldGeneration, "ruling_id", m.RulingID, "receipt_id", m.ReceiptID, "ruled_by", rulerParentAgent, "conversation_id", accepted.ConversationID,
		"standing_agent_id", accepted.StandingAgentID, "operation_id", actor.OperationID, "reason_bytes", len(text), "disposition", m.Disposition)
	return m, nil
}

// refuseHoldRuling logs a refused agent ruling and returns its cause. The
// answer's length is logged, never its text.
func (s *Store) refuseHoldRuling(ctx context.Context, runID, taskID, attemptID, holdID seam.OpaqueID, cause string, refusal error) error {
	s.log.Info("DAG worker hold ruling by agent refused", "module", "dag", "receipt", true, "run_id", runID, "task_id", taskID, "attempt_id", attemptID,
		"hold_id", holdID, "cause", cause, "effect", "hold unchanged")
	return refusal
}

// The dag tool finds this method by interface (internal/tools/dag holdRuler).
var _ interface {
	RuleHoldAsAgent(context.Context, seam.LiveControlActor, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, string) (seam.DAGHoldMutation, error)
} = (*Store)(nil)
