package goals

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordGoalUsageAttributionRepairs records repairs for one goal and writes
// the goal file once. Recovery attributes every usage attempt of a child
// operation; a long child has hundreds, and saving after each one rewrote the
// whole goal file (and told every reader it changed) once per attempt - 927
// times in three minutes at the 2026-11-22 04:26 restart. A repair that fails
// is reported and skipped; the others are still recorded, as when each was
// saved alone. It reports, per repair, whether it changed the goal's accounting.
func (s *Store) RecordGoalUsageAttributionRepairs(ctx context.Context, repairs []seam.GoalUsageAttributionRepair) ([]bool, error) {
	changes := make([]bool, len(repairs))
	if len(repairs) == 0 {
		return changes, nil
	}
	first := repairs[0]
	if err := validateAttributionRepair(&first); err != nil {
		return changes, err
	}
	goalID := first.Candidate.GoalID
	// A repair decides which goal an attempt belongs to across every goal (link lock), then writes this one.
	s.cross.link.Lock()
	defer s.cross.link.Unlock()
	defer s.lockGoal(goalID, "attribution_repairs")()
	g, err := s.load(goalID)
	if err != nil {
		return changes, err
	}
	var failures []error
	var observed []seam.GoalUsageAttributionRepair
	applied := 0
	for i, repair := range repairs {
		if i > 0 {
			if err = validateAttributionRepair(&repair); err == nil && repair.Candidate.GoalID != goalID {
				err = fmt.Errorf("goals: attribution repair batch names goal %s, not %s", repair.Candidate.GoalID, goalID)
			}
			if err != nil {
				failures = append(failures, err)
				continue
			}
		} else {
			repair = first
		}
		done, changed, fresh, applyErr := s.applyAttributionRepair(g, repair)
		if applyErr != nil {
			failures = append(failures, applyErr)
			continue
		}
		applied++
		changes[i] = changed
		if fresh {
			observed = append(observed, done)
		}
	}
	if applied == 0 {
		return changes, errors.Join(failures...)
	}
	if err = s.save(g); err != nil {
		for i := range changes {
			changes[i] = false
		}
		return changes, errors.Join(append(failures, err)...)
	}
	for _, done := range observed {
		c := done.Candidate
		s.logEvent("goal child usage attribution recovery observed", "goal_id", c.GoalID, "goal_revision", c.GoalRevision,
			"work_origin_id", c.WorkOriginID, "parent_operation_id", c.ParentOperationID, "operation_id", done.Source.OperationID,
			"attempt_id", done.AttemptID, "disposition", done.Disposition, "cause_type", done.Cause, "batch_size", len(repairs))
	}
	return changes, errors.Join(failures...)
}
