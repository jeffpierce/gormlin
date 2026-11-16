package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// GoalStateReader is the goal owner's answer for a goal's lifecycle state.
type GoalStateReader interface {
	GoalLifecycleState(context.Context, seam.OpaqueID) (seam.GoalState, error)
}

// SetGoalStateReader connects the goal owner at composition, so work held
// because its goal was not active starts when the goal is active again.
func (s *Store) SetGoalStateReader(r GoalStateReader) {
	s.mu.Lock()
	s.goalStates = r
	s.mu.Unlock()
}

// heldForGoal reports whether a task's current attempt ended held because the
// run's goal was not active, so nothing of it was sent. A cancel requested on
// the attempt keeps it held: the operator asked for it not to run.
func heldForGoal(t *taskDoc, a *attemptDoc) bool {
	return t != nil && a != nil && t.State == "held" && a.State == "held" && seam.GoalNotActiveReason(a.Reason) &&
		!a.CancelRequested && a.AdmissionPending == nil
}

func goalHeldTasks(r *runDoc) []seam.OpaqueID {
	if r.StopRequested || r.GoalID == "" {
		return nil
	}
	var ids []seam.OpaqueID
	for _, t := range r.Tasks {
		if heldForGoal(t, r.currentAttempt(t)) && !descendantAttempts(r, t.ID) {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// releaseGoalHeldTasks admits a new attempt for each task whose work was held
// because the run's goal was not active, once that goal is active again. It
// reads only the run file and the goal file, so a task held before a restart
// starts after one as well.
func (s *Store) releaseGoalHeldTasks(ctx context.Context, producer *conversation.WorkProducer, runID seam.OpaqueID, limit int) (int, error) {
	var goalID seam.OpaqueID
	var ids []seam.OpaqueID
	if err := s.read(runID, func(r *runDoc) error { goalID, ids = r.GoalID, goalHeldTasks(r); return nil }); err != nil || len(ids) == 0 {
		return 0, err
	}
	s.mu.Lock()
	reader := s.goalStates
	s.mu.Unlock()
	if reader == nil {
		return 0, invalid("goal_state_reader", "The goal owner is not connected, so work held for its goal cannot be started again.")
	}
	state, err := reader.GoalLifecycleState(ctx, goalID)
	if err != nil || state != seam.GoalActive {
		return 0, err
	}
	released := 0
	for _, taskID := range ids {
		if released >= limit {
			break
		}
		ok, err := s.releaseGoalHeldTask(ctx, producer, runID, taskID, goalID)
		if err != nil {
			return released, err
		}
		if ok {
			released++
		}
	}
	return released, nil
}

// releaseGoalHeldTask re-checks the task under the admission lock and admits
// its next attempt; it reports whether one was admitted.
func (s *Store) releaseGoalHeldTask(ctx context.Context, producer *conversation.WorkProducer, runID, taskID, goalID seam.OpaqueID) (bool, error) {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	if err := tryTaskAdmission(ctx, &s.admit); err != nil {
		return false, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer s.releaseAdmission(notices)
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return false, err
	}
	t := run.task(taskID)
	source := run.currentAttempt(t)
	if run.StopRequested || run.GoalID != goalID || !heldForGoal(t, source) || descendantAttempts(run, taskID) {
		return false, nil
	}
	attempt, err := s.admitTaskLocked(ctx, producer, runID, taskID, true)
	if err != nil {
		return false, err
	}
	s.admissionLogger(ctx).Info("DAG task started again: its goal is active", "module", "dag", "receipt", true, "run_id", runID,
		"task_id", taskID, "goal_id", goalID, "source_attempt_id", source.ID, "attempt_id", attempt.AttemptID,
		"cause", seam.CauseGoalNotActive, "effect", "a new attempt carries the work that was held while the goal was not active")
	return true, nil
}
