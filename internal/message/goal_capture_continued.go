package message

import (
	"log/slog"
)

// logGoalCaptureContinued is the receipt of a request sent although its goal
// capture failed (goal provenance, inbox attribution, snapshot or control
// admission unreadable). Attribution is bookkeeping: it never stops the
// person's work. When the snapshot itself was captured (only the control
// admission failed) the turn still counts against that goal.
func logGoalCaptureContinued(log *slog.Logger, job *dispatchJob, cause error) {
	goalID, effect := any(nil), "the request is sent; this turn is not counted against a goal"
	if goal := job.op.goalExecution; goal != nil {
		goalID, effect = goal.GoalID, "the request is sent and counted against its goal; its goal control admission was not recorded"
	}
	log.Warn("message: goal attribution unavailable; sending anyway", "receipt", true, "decision_point", "goal_snapshot_capture",
		"operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID, "goal_id", goalID,
		"cause_type", typedCauseType(cause), "cause", cause.Error(), "effect", effect)
}
