package goals

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logControlSaved is the "saved" line of a pause, stop or resume: what it did to the goal and how long
// the save took, including the wait for the goal's own lock. A revision the caller saw that is not the latest is
// noted here and nowhere refused: the command applies to the latest state (gormlin:152).
func (s *Store) logControlSaved(receipt seam.GoalReceipt, caller seam.GoalCommandContext, from seam.GoalState, observed uint64, lockWait, total time.Duration) {
	if s == nil || s.log == nil {
		return
	}
	disposition := "changed"
	if from == receipt.State {
		disposition = "already_" + string(receipt.State)
	}
	attrs := []any{"module", "goals", "receipt", true, "goal_id", receipt.GoalID, "command_id", receipt.CommandID, "receipt_id", receipt.ReceiptID,
		"action", receipt.Action, "actor", receipt.Actor, "actor_agent_id", receipt.ActorAgentID, "from_state", from, "state", receipt.State,
		"goal_revision", receipt.Revision, "disposition", disposition, "lock_wait_ms", lockWait.Milliseconds(), "elapsed_ms", total.Milliseconds(),
		"direct_human_request", caller.DirectHumanRequest}
	if observed != 0 && observed+1 != receipt.Revision {
		attrs = append(attrs, "observed_goal_revision", observed, "observed_revision_stale", true, "effect", "applied to the latest state; the older revision is only recorded")
	}
	s.log.Info("goal control saved", attrs...)
}
