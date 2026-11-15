package dag

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// WorktreeFeedbackSource resolves retained task provenance, not permission to
// retry the DAG attempt. The review owner admits a new operator inbox message.
func (s *Store) WorktreeFeedbackSource(ctx context.Context, runID, taskID, attemptID seam.OpaqueID) (seam.DAGWorkerTarget, seam.WorkBindingIntent, *seam.RouteModelCoordinate, error) {
	var target seam.DAGWorkerTarget
	var binding seam.WorkBindingIntent
	var model *seam.RouteModelCoordinate
	err := s.read(runID, func(r *runDoc) error {
		t, a := r.attempt(attemptID)
		if t == nil || a == nil || t.ID != taskID || t.Current != attemptID || r.StopRequested || a.CancelRequested || a.Worktree == nil || r.WorktreeBase == nil {
			return invalid("review_worktree_attempt", "The current worktree attempt is unavailable or stopped.")
		}
		ad := a.Admission
		if ad == nil || ad.Producer.PrincipalID != seam.OpaqueID(r.Principal) || ad.WorkOriginID != a.WorkOriginID || ad.Upstream == nil || ad.Upstream.RunID != runID || ad.Upstream.TaskID != taskID || ad.Upstream.AttemptID != attemptID || ad.Child.ConversationID == "" || ad.Child.StandingAgentID == "" {
			return invalid("review_worktree_source", "The retained worktree admission does not match the current task.")
		}
		if (ad.Binding.ModelBindingID == "") == (ad.RouteModel == nil) || ad.RouteModel != nil && !validDAGRouteChoice(ad.RouteModel) {
			return invalid("review_worktree_selection", "The retained worktree model selection is unavailable.")
		}
		target = seam.DAGWorkerTarget{RunID: runID, TaskID: taskID, AttemptID: attemptID, WorkOriginID: a.WorkOriginID, OperationID: seam.OpaqueID(a.OperationID), PrincipalID: seam.OpaqueID(r.Principal), StandingAgentID: ad.Child.StandingAgentID, Child: ad.Child, ConfigRevision: ad.ConfigRevision}
		binding = ad.Binding
		if ad.RouteModel != nil {
			model = cloneDAGRouteModel(ad.RouteModel)
		}
		return nil
	})
	if err == nil {
		s.log.DebugContext(ctx, "dag.worktree.feedback_source", "module", "dag", "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "work_origin_id", target.WorkOriginID, "conversation_id", target.Child.ConversationID)
	}
	return target, binding, model, err
}
