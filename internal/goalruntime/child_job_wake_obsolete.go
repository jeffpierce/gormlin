package goalruntime

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// finishIfObsolete ends a child-job wake the goal has already moved past (goals.ChildWakeObsolete): a later
// decision owns the goal's next step, or Resume superseded this one. After a move that later decision is the
// one the move's Resume made in the new chat, so the wake's purpose, continuing the goal once the child ended,
// is carried there. The wake itself can never be restored, so it is finished, marked on its decision so it is
// not listed again, and logged. done is false when the goal has not moved past it.
func (r *Runtime) finishIfObsolete(ctx context.Context, candidate goals.ChildJobWakeCandidate, d seam.GoalContinuationDecision,
	target seam.GoalTarget, lineage continuationLineage, observed string) (done bool, err error) {
	why, obsolete, err := r.store.ChildWakeObsolete(ctx, candidate.GoalID, d.DecisionID)
	if err != nil || !obsolete {
		return false, err
	}
	if err = r.store.FinishChildJobWake(ctx, candidate.GoalID, candidate.Job); err != nil {
		return true, err
	}
	to := target.Current.ConversationID
	if why.LaterChat != "" {
		to = why.LaterChat
	}
	// One superseded record per decision: one already written (Resume's, or the goal store's when the wake's
	// inbox item ended unadmitted) is the decision's end; this only finishes the wake.
	if !why.Recorded {
		err = r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: goals.ChildWakeObsoleteCauseCode,
			Cause: "The child job's wake was finished: the goal had already moved past it (" + why.Cause + ", " + string(lineage) + ").", Target: target.Current})
	}
	slog.Default().Info("goal child wake finished as obsolete", "module", "goals", "receipt", true, "goal_id", candidate.GoalID,
		"job_id", candidate.Job.JobID, "job_attempt_id", candidate.Job.JobAttemptID, "decision_id", d.DecisionID, "decision_goal_revision", d.GoalRevision,
		"from_conversation_id", d.Target.Current.ConversationID, "from_original_conversation_id", d.Target.Original.ConversationID,
		"to_conversation_id", to, "lineage", lineage, "cause", why.Cause, "delivery", observed, "later_decision_id", why.Later,
		"later_outcome", why.LaterOutcome, "already_recorded", why.Recorded, "record_failed", err != nil,
		"effect", "no wake replayed; the goal's later decision carries it on in its current chat")
	return true, err
}

// movedChildWakeHeld is the cause for a wake aimed at a chat the goal was moved away from while nothing has yet
// followed its decision: the Resume the move sends (or the operator's Resume of a goal paused when it was moved,
// or a boot's restart turn) is what continues the goal in its new chat, and that later decision makes this wake
// obsolete. Replaying it in the old chat would be withdrawn at delivery, so nothing is replayed. It is returned
// as an error so the child-wake watcher (cmd/gormlin goal_child_wake_watch.go) logs it once and rechecks at the
// next goal write, which is where that later decision lands.
func movedChildWakeHeld(candidate goals.ChildJobWakeCandidate, d seam.GoalContinuationDecision, target seam.GoalTarget) error {
	return fmt.Errorf("goal child wake waits for the moved goal's next decision: decision %s aimed at chat %s, which the goal was moved away from; "+
		"nothing is replayed there, and the wake is finished once the goal's Resume or next turn in chat %s is decided",
		d.DecisionID, d.Target.Current.ConversationID, target.Current.ConversationID)
}
