package goalruntime

import (
	"context"
	"fmt"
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
		cause := fmt.Sprintf("the moved goal read returned %d goals", len(page.Goals))
		if err != nil {
			cause = err.Error()
		}
		slog.Default().Warn("goal move did not continue the goal in its new chat", "module", "goals", "receipt", true, "goal_id", moved.GoalID,
			"move_command_id", moved.CommandID, "outcome", "goal_unreadable", "cause", cause, "effect", "the goal is in its new chat; no turn started; Resume continues it")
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
	_, effect, err := r.applyGoal(ctx, resume, caller)
	logMoveFollowUp(moved, resume.CommandID, chainBlocked, effect, err)
	return err
}

// logMoveFollowUp says what the move's Resume did. Only a turn that started,
// or a running turn or queued input the goal joined, continued the goal.
func logMoveFollowUp(moved seam.GoalReceipt, resumeCommand seam.OpaqueID, wasBlocked bool, effect kickoffEffect, err error) {
	attrs := []any{"module", "goals", "receipt", true, "goal_id", moved.GoalID, "move_command_id", moved.CommandID,
		"resume_command_id", resumeCommand, "was_blocked", wasBlocked, "kickoff", effect.Disposition}
	switch {
	case err != nil:
		slog.Default().Warn("goal move did not continue the goal in its new chat", append(attrs, "outcome", "follow_up_failed",
			"cause", err.Error(), "effect", "the goal is in its new chat; no turn started; Resume tries again")...)
	case effect.Disposition == "started_or_nothing_to_start":
		slog.Default().Info("goal move continued the goal in its new chat", append(attrs, "outcome", "turn_started")...)
	case effect.Joined:
		slog.Default().Info("goal move continued the goal in its new chat", append(attrs, "outcome", "joined", "cause", effect.Cause)...)
	default:
		cause := effect.Cause
		if cause == "" {
			cause = effect.Skipped
		}
		slog.Default().Info("goal move saved the Resume; no turn started yet", append(attrs, "outcome", "not_started", "cause", cause)...)
	}
}
