package workexecution

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordGoalChildResult is the goal's side of the fan-in rule (project lead,
// 2026-11-06). A coordinator child's turn that ended, with its own
// subagents or jobs still outstanding, is not the child's completion: the
// goal keeps the child outstanding and logs the hold. The child's completion is
// recorded at the result that wakes the parent, which for a quiet child is the
// turn on which it goes idle with all of its work finished.
func (e *Executor) recordGoalChildResult(ctx context.Context, goal, origin seam.OpaqueID, obs seam.ChildResultObservation, state string, disp seam.ChildResultDisposition) error {
	if state == "completed" && disp.Outstanding > 0 {
		e.log.Info("goal child held for fan-in", "receipt", true, "goal_id", safeID(goal), "child_origin_id", safeID(origin),
			"result_id", safeID(obs.ResultID), "reason", disp.Reason, "outstanding", disp.Outstanding, "outstanding_children", disp.Children,
			"outstanding_jobs", disp.Jobs, "effect", "the goal keeps this child outstanding until it is idle with all of its own work finished", "quiet_turn", disp.Quiet)
		return nil
	}
	if err := e.goalChildren.RecordGoalChildOriginOutcomeUnnotified(ctx, goal, origin, state, obs.SourceObservedAt); err != nil {
		return err
	}
	e.log.Info("goal child outcome recorded", "receipt", true, "goal_id", safeID(goal), "child_origin_id", safeID(origin),
		"result_id", safeID(obs.ResultID), "state", state, "wake_reason", disp.Reason, "outstanding", disp.Outstanding,
		"outstanding_children", disp.Children, "outstanding_jobs", disp.Jobs,
		"effect", "the goal counts this child as finished; its own work was done when this result was captured")
	return nil
}
