package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// writeQuietAttempt freezes the full replacement before the original pinned
// CAS. A false attempted result proves this call did not reach storage I/O;
// errors or panics after entry leave the existing hold for reconciliation.
func (s *Store) writeQuietAttempt(ctx context.Context, st *childState, obs seam.ChildResultObservation, rec childQuietResult, pin *jobfiles.FinalizationPin) (attempted bool, err error) {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	childJobMu.Lock()
	defer childJobMu.Unlock()
	job, archived, err := s.homes.Jobs.ReadRetained(string(obs.ChildWorkOriginID))
	if err != nil {
		return false, fmt.Errorf("read active child for quiet result: %w", err)
	}
	if archived {
		return false, journalError(seam.CodeRouteUnavailable, "child_quiet_job_archived", "The child assignment is archived; retry after recovery.")
	}
	retained, _, found, err := captureSettlementEvidence(job, obs)
	if err != nil || !found {
		return false, journalError(seam.CodeRouteUnavailable, "child_quiet_result_unavailable", "The exact child result is unavailable for quiet publication.")
	}
	for _, old := range retained.Quiet {
		if old.ResultID == obs.ResultID {
			return false, admissionConflict("child_quiet_identity_changed", "A quiet result already exists and needs reconciliation.")
		}
	}
	retained.Quiet = append(retained.Quiet, rec)
	next := job
	next.Body, err = json.Marshal(retained)
	if err != nil {
		return false, err
	}
	next = jobfiles.PrepareActiveReplacement(next)
	if err = prepareQuietAttempt(st, obs.ResultID, next); err != nil {
		return false, err
	}
	var notify func()
	defer func() {
		if notify != nil {
			finishAfterStateNotifications(ctx, notify)
		}
	}()
	matched, attempted, err := s.homes.Jobs.ReplaceActiveIfUnchangedPinned(ctx, job, next, pin, &notify)
	if err != nil {
		return attempted, err
	}
	if !matched {
		return attempted, journalError(seam.CodeRouteUnavailable, "child_quiet_job_changed", "The child assignment changed during quiet publication; retry.")
	}
	return attempted, nil
}
