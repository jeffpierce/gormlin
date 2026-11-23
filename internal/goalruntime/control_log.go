package goalruntime

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logControlArrived is the first line of a pause or resume (Stop logs its own in stopGoal): which goal,
// who asked, and the revision the caller saw. The revision is only recorded, never compared.
func logControlArrived(command seam.GoalCommand, caller seam.GoalCommandContext) {
	if command.Action != seam.GoalPause && command.Action != seam.GoalResume {
		return
	}
	slog.Default().Info("goal control arrived", "module", "goals", "receipt", true, "goal_id", command.GoalID, "command_id", command.CommandID,
		"action", command.Action, "actor", caller.Actor, "actor_agent_id", caller.StandingAgentID, "direct_human_request", caller.DirectHumanRequest,
		"observed_goal_revision", command.GoalRevision)
}

// logControlEffect is the effect line after a saved create or resume tried to start the goal's next
// turn: started, not started for a plain reason (a continuation already runs, the goal waits), or failed.
func logControlEffect(receipt seam.GoalReceipt, disposition, cause string, arrived time.Time) {
	level := slog.LevelInfo
	if disposition == "failed" {
		level = slog.LevelWarn
	}
	slog.Default().Log(context.Background(), level, "goal control effect", "module", "goals", "receipt", true, "goal_id", receipt.GoalID, "command_id", receipt.CommandID,
		"action", receipt.Action, "goal_revision", receipt.Revision, "disposition", disposition, "cause", cause, "elapsed_ms", time.Since(arrived).Milliseconds())
}
