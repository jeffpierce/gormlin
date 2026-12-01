package goalruntime

import (
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logCancellationClassification records, at the decision point, why a primary
// goal turn that ended cancelled was or was not treated as an operator's Stop,
// and the evidence for it: the message authority marks an operation its own
// shutdown cancelled, and an operator Stop clears that mark. The effect it
// reports follows the boundary decision, so a cancel caused by the goal's own
// Pause or Stop never claims the goal stays active.
func logCancellationClassification(snapshot seam.GoalExecutionSnapshot, hostShutdown bool, decision seam.GoalContinuationDecision, goalState seam.GoalState) {
	classification, evidence, effect := cancellationClassification(hostShutdown, decision, goalState)
	slog.Default().Info("goal primary operation cancellation classified", "module", "goals", "receipt", true,
		"goal_id", snapshot.GoalID, "operation_id", snapshot.OperationID, "classification", classification,
		"evidence", evidence, "goal_state_observed", goalState, "decision_id", decision.DecisionID,
		"decision", decision.Outcome, "decision_reason", decision.Reason, "effect", effect)
}

// cancellationClassification names the cancel and its effect from the host
// shutdown mark and the decision the boundary actually made.
func cancellationClassification(hostShutdown bool, decision seam.GoalContinuationDecision, goalState seam.GoalState) (classification, evidence, effect string) {
	if hostShutdown {
		return "host_shutdown",
			"the message authority was shutting down and no operator cancel was recorded for this operation",
			"goal stays active; the next boot continues it once"
	}
	evidence = "no host shutdown cancellation was recorded for this operation"
	if decision.Outcome == seam.GoalBoundaryAwaitOperator {
		return "operator_turn_stop", evidence,
			"turn stops; goal stays active and parks until " + operatorStopContinuationTrigger()
	}
	return "operator_turn_stop", evidence,
		fmt.Sprintf("turn stops; goal is %s (decision %s); no continuation is scheduled", goalState, decision.Outcome)
}

// operatorStopContinuationTrigger says what continues a goal whose turn the
// operator stopped, from the real check-in interval.
func operatorStopContinuationTrigger() string {
	return "the operator's next message in this chat or the goal check-in after " + seam.GoalCheckInInterval.String() + " idle"
}
