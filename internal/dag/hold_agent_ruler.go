package dag

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RuleHoldAsAgent answers a worker's task_hold on behalf of an agent that may
// rule on the run: the agent that submitted it (from its own conversation or a
// context-rollover successor) or any agent above it in the spawn chain up to
// Prime (mayRule). Any other caller, including the run's workers (a worker may not
// answer its own hold: that would bypass the operator), is refused with a typed
// error naming the hold and who may rule, and the hold stays open for them or
// the operator (Board or Jobs, RuleHold). The ruling lands on the task's current
// hold; text is what task_hold returns to the worker and is optional (over 4096
// bytes it is cut, never refused). The ruling is recorded in the run log and the
// debug log with who ruled.
func (s *Store) RuleHoldAsAgent(ctx context.Context, actor seam.LiveControlActor, runID, taskID seam.OpaqueID, text string) (seam.DAGHoldMutation, error) {
	if !validHoldID(runID) || !validHoldID(taskID) {
		return seam.DAGHoldMutation{}, invalid("hold_command_shape", "A worker-hold ruling needs run_id and task_id from status.")
	}
	text = s.boundRulingText(runID, taskID, "rule_hold", text)
	if strings.TrimSpace(text) == "" {
		text = "The agent that manages this run ruled on your hold without further text. Continue with your best judgment."
	}
	var parent seam.ConversationCoordinate
	var target *seam.DAGHoldSnapshot
	var attemptID seam.OpaqueID
	if err := s.read(runID, func(r *runDoc) error {
		parent = r.Parent
		if t := r.task(taskID); t != nil {
			attemptID = t.Current
			if h := currentHold(r, t, seam.DAGHoldRulingCommand{}); h != nil {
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
	allowed, via, err := s.mayRule(ctx, parent, accepted)
	if err != nil {
		return seam.DAGHoldMutation{}, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, "parent_unreadable", err)
	}
	if !allowed {
		return seam.DAGHoldMutation{}, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, "worker_hold_not_parent",
			held("worker_hold_not_parent", notYoursText+" "+named+" is not yours to answer. The hold is unchanged and waits for one of them."))
	}
	if target == nil {
		return seam.DAGHoldMutation{}, s.refuseHoldRuling(ctx, runID, taskID, attemptID, "", "worker_hold_missing",
			invalid("worker_hold_missing", "No worker hold is recorded for "+named+"; read status for the run's holds."))
	}
	m, err := s.ruleHold(ctx, seam.DAGHoldRulingCommand{CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), RunID: runID, TaskID: taskID,
		HoldID: holdID, Action: "reply", Reply: text}, rulerParentAgent)
	if err != nil {
		return m, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, "rule_failed", err)
	}
	if m.Error != nil {
		return m, s.refuseHoldRuling(ctx, runID, taskID, attemptID, holdID, diagnosticCause(m.Error), *m.Error)
	}
	s.log.Info("DAG worker hold ruled by agent", "module", "dag", "receipt", true, "run_id", runID, "task_id", taskID, "attempt_id", m.AttemptID, "hold_id", m.HoldID,
		"hold_generation", m.HoldGeneration, "ruling_id", m.RulingID, "receipt_id", m.ReceiptID, "ruled_by", rulerParentAgent, "via", via, "conversation_id", accepted.ConversationID,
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
	RuleHoldAsAgent(context.Context, seam.LiveControlActor, seam.OpaqueID, seam.OpaqueID, string) (seam.DAGHoldMutation, error)
} = (*Store)(nil)
