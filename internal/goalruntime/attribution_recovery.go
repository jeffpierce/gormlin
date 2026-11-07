package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReconcileUsageAttributionPage repairs only child work whose exact goal link,
// parent snapshot, child origin, invocation, and canonical usage attempt agree.
func (r *Runtime) ReconcileUsageAttributionPage(ctx context.Context, cursor string, limit int) (string, bool, error) {
	if r == nil || r.store == nil {
		return "", false, fmt.Errorf("goal attribution recovery requires an available store")
	}
	page, err := r.store.GoalChildAttributionRecoveryPage(ctx, cursor, limit)
	if err != nil {
		return "", false, err
	}
	var failures []error
	productive := false
	for _, candidate := range page.Candidates {
		if err = ctx.Err(); err != nil {
			return page.NextCursor, productive, errors.Join(errors.Join(failures...), err)
		}
		changed, reconcileErr := r.reconcileChildAttribution(ctx, candidate)
		productive = productive || changed
		if reconcileErr != nil {
			failures = append(failures, reconcileErr)
		}
	}
	return page.NextCursor, productive, errors.Join(failures...)
}

// ReconcileUsageAttribution repeats bounded cursor passes only after durable
// snapshot or membership inserts, allowing earlier descendants to see a newly
// repaired parent during this startup. Repeated incomplete observations do not
// keep the loop alive.
func (r *Runtime) ReconcileUsageAttribution(ctx context.Context, limit int) error {
	r.tally.reset()
	var failures []error
	for ctx.Err() == nil {
		productivePass := false
		r.tally.startPass()
		for cursor := ""; ctx.Err() == nil; {
			next, productive, err := r.ReconcileUsageAttributionPage(ctx, cursor, limit)
			productivePass = productivePass || productive
			if err != nil {
				failures = append(failures, err)
			}
			if next == "" {
				break
			}
			if next == cursor {
				failures = append(failures, fmt.Errorf("goal attribution recovery cursor repeated"))
				return errors.Join(errors.Join(failures...), ctx.Err())
			}
			cursor = next
		}
		if !productivePass {
			return errors.Join(errors.Join(failures...), ctx.Err())
		}
	}
	return errors.Join(errors.Join(failures...), ctx.Err())
}

func (r *Runtime) reconcileChildAttribution(ctx context.Context, candidate seam.GoalChildAttributionCandidate) (bool, error) {
	r.tally.add(func(c *AttributionRecoveryCounts) { c.Candidates++ })
	if !candidate.ParentSnapshotValid {
		r.tally.add(func(c *AttributionRecoveryCounts) { c.Incomplete++ })
		r.tally.notAttributable("parent_goal_snapshot_unavailable")
		return r.store.RecordGoalUsageAttributionRepair(ctx, seam.GoalUsageAttributionRepair{Candidate: candidate,
			Disposition: "incomplete", Cause: "exact parent goal snapshot is unavailable or inconsistent", ObservedAt: time.Now().UTC()})
	}
	if r.childAttributionReader == nil || r.usageOperations == nil {
		return false, fmt.Errorf("goal attribution recovery readers are unavailable")
	}
	source, err := r.childAttributionReader.ReadGoalChildAttributionSource(ctx, candidate.ParentOperationID, candidate.WorkOriginID)
	if err != nil {
		r.tally.add(func(c *AttributionRecoveryCounts) { c.Incomplete++ })
		_, recordErr := r.store.RecordGoalUsageAttributionRepair(ctx, seam.GoalUsageAttributionRepair{Candidate: candidate,
			Disposition: "incomplete", Cause: "canonical child execution evidence is unavailable", ObservedAt: time.Now().UTC()})
		reason := "child_execution_evidence_unavailable"
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
			reason = typed.UnderlyingCause.Type
			err = fmt.Errorf("child %s of parent operation %s: %w (reason %s)", candidate.WorkOriginID, candidate.ParentOperationID, err, typed.UnderlyingCause.Type)
		}
		r.tally.notAttributable(reason)
		return false, errors.Join(err, recordErr)
	}
	if candidate.ParentWorkOriginID != "" && source.ParentWorkOriginID != candidate.ParentWorkOriginID {
		r.tally.add(func(c *AttributionRecoveryCounts) { c.Conflict++ })
		r.tally.notAttributable("parent_lineage_conflict")
		return r.store.RecordGoalUsageAttributionRepair(ctx, seam.GoalUsageAttributionRepair{Candidate: candidate, Source: source,
			Disposition: "conflict", Cause: "parent work-origin lineage differs from the goal snapshot", ObservedAt: time.Now().UTC()})
	}
	attempts, err := r.usageOperations.AttemptsByOperation(ctx, source.OperationID)
	if err != nil {
		return false, err
	}
	if len(attempts) == 0 {
		r.tally.add(func(c *AttributionRecoveryCounts) { c.NoUsageAttempts++ })
		r.tally.notAttributable("no_usage_attempts")
		return r.store.RecordGoalUsageAttributionRepair(ctx, seam.GoalUsageAttributionRepair{Candidate: candidate, Source: source,
			Disposition: "no_usage_attempts", Cause: "canonical operation has no retained usage attempts", ObservedAt: time.Now().UTC()})
	}
	var failures []error
	productive := false
	for _, attempt := range attempts {
		if attempt.Attribution.OperationID != source.OperationID || attempt.Attribution.AttemptID == "" {
			failures = append(failures, fmt.Errorf("usage attempt does not match the exact child operation"))
			continue
		}
		repair := seam.GoalUsageAttributionRepair{Candidate: candidate, Source: source, AttemptID: attempt.Attribution.AttemptID,
			Disposition: "attributed", ObservedAt: time.Now().UTC()}
		changed, recordErr := r.store.RecordGoalUsageAttributionRepair(ctx, repair)
		if recordErr == nil {
			r.tally.attributed(changed)
		}
		productive = productive || changed
		if recordErr != nil {
			failures = append(failures, recordErr)
		}
	}
	return productive, errors.Join(failures...)
}
