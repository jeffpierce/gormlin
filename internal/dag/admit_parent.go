package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// parentAtUse puts the parent conversation's current coordinate into the
// child command just before the child is admitted. The parent's own turns
// (its end of turn, a delivered child result) advance its head at any time,
// and worktree provisioning before this point takes seconds, so the
// coordinate read while planning can be stale by now (witnessed 2026-11-03:
// generation 21 planned, the parent committed 22 during git worktree add,
// admission refused). Child admission still checks this coordinate against
// the parent's head and refuses a stale one at the point of cause.
func (s *Store) parentAtUse(ctx context.Context, run *runDoc, taskID seam.OpaqueID, plan *taskAdmissionPlan) error {
	planned := plan.Command.Source
	current, err := s.conversations.ReadConversationCoordinate(ctx, run.Parent.ConversationID)
	if err != nil {
		return err
	}
	if current.StandingAgentID != run.Parent.StandingAgentID {
		return held("parent_standing_changed", "The saved parent standing agent changed")
	}
	plan.Command.Source, plan.Command.Destination = current, current
	s.admissionLogger(ctx).Info("DAG parent coordinate read at admission", "module", "dag", "run_id", run.RunID, "task_id", taskID,
		"conversation_id", current.ConversationID, "head_id", current.HeadID, "generation", current.Generation,
		"planned_generation", planned.Generation, "parent_advanced", planned != current)
	return nil
}

// childRefused logs a refused child admission with the parent coordinate it
// named, then discards the attempt's unused worktree.
func (s *Store) childRefused(ctx context.Context, run *runDoc, taskID seam.OpaqueID, plan taskAdmissionPlan, wt *worktreeDoc, cause error) {
	parent := plan.Command.Source
	s.admissionLogger(ctx).Log(ctx, refusalLevel(cause), "DAG child admission refused", refusalAttrs(cause, "attempt not started; worktree cleanup will be attempted", "module", "dag", "run_id", run.RunID, "task_id", taskID,
		"parent_conversation_id", parent.ConversationID, "parent_head_id", parent.HeadID, "parent_generation", parent.Generation,
		"cause", diagnosticCause(cause))...)
	s.discardWorktree(ctx, run, wt, cause)
}
