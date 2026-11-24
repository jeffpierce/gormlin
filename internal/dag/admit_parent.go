package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// childRefused logs a refused child admission with the parent coordinate it
// named, then discards the attempt's unused worktree.
func (s *Store) childRefused(ctx context.Context, run *runDoc, taskID seam.OpaqueID, plan taskAdmissionPlan, wt *worktreeDoc, cause error) {
	parent := plan.Command.Source
	s.admissionLogger(ctx).Log(ctx, refusalLevel(cause), "DAG child admission refused", refusalAttrs(cause, "attempt not started; worktree cleanup will be attempted", "module", "dag", "run_id", run.RunID, "task_id", taskID,
		"parent_conversation_id", parent.ConversationID, "parent_head_id", parent.HeadID, "parent_generation", parent.Generation,
		"cause", diagnosticCause(cause))...)
	s.discardWorktree(ctx, run, wt, cause)
}
