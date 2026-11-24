package goalruntime

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// continueMovedGoal carries a moved goal on in its new chat through the same
// Resume the operator's button sends, which already knows a turn still running
// in the old chat (it waits for it) and a wake left there (it replaces it).
// That happens when the goal was active, or blocked only because its chat could
// no longer be read: the move is the fix for that blocker. Any other blocker,
// a pause or a spent budget stays as the person left it.
func (r *Runtime) continueMovedGoal(ctx context.Context, moved seam.GoalReceipt, caller seam.GoalCommandContext) error {
	page, err := r.store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: moved.GoalID, PrincipalID: caller.PrincipalID, Limit: 1, Projection: seam.GoalReadCurrent})
	if err != nil || len(page.Goals) != 1 {
		return err
	}
	goal := page.Goals[0]
	chainBlocked := goal.State == seam.GoalBlocked && goal.Blocker != nil && goal.Blocker.Kind == "target_chain_unavailable"
	if goal.State != seam.GoalActive && !chainBlocked {
		slog.Default().Info("goal move left the goal as it was", "module", "goals", "receipt", true, "goal_id", moved.GoalID,
			"command_id", moved.CommandID, "state", goal.State, "effect", "no turn queued; Resume continues it in the new chat")
		return nil
	}
	resume := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: seam.GoalResume, GoalID: moved.GoalID}
	_, err = r.ApplyGoal(ctx, resume, caller)
	slog.Default().Info("goal move continued the goal in its new chat", "module", "goals", "receipt", true, "goal_id", moved.GoalID,
		"move_command_id", moved.CommandID, "resume_command_id", resume.CommandID, "was_blocked", chainBlocked, "follow_up_error", err)
	if _, waiting := err.(ResumeNotStarted); waiting {
		return nil
	}
	return err
}
