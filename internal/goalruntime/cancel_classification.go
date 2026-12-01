package goalruntime

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logCancellationClassification records, at the decision point, why a primary
// goal turn that ended cancelled was or was not treated as an operator's Stop,
// and the evidence for it: the message authority marks an operation its own
// shutdown cancelled, and an operator Stop clears that mark.
func logCancellationClassification(snapshot seam.GoalExecutionSnapshot, hostShutdown bool, decision seam.GoalContinuationDecision, goalState seam.GoalState) {
	classification, evidence, effect := "operator_turn_stop",
		"no host shutdown cancellation was recorded for this operation",
		"turn stops; goal stays active and parks until the operator's next chat message or regular goal check-in"
	if hostShutdown {
		classification, evidence, effect = "host_shutdown",
			"the message authority was shutting down and no operator cancel was recorded for this operation",
			"goal stays active; the next boot continues it once"
	}
	slog.Default().Info("goal primary operation cancellation classified", "module", "goals", "receipt", true,
		"goal_id", snapshot.GoalID, "operation_id", snapshot.OperationID, "classification", classification,
		"evidence", evidence, "goal_state_observed", goalState, "decision_id", decision.DecisionID,
		"decision", decision.Outcome, "decision_reason", decision.Reason, "effect", effect)
}
