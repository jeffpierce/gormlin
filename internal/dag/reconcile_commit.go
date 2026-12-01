package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) commitReconciled(ctx context.Context, runID seam.OpaqueID, seen []observed) error {
	_, err := s.commitReconciledSaved(ctx, runID, seen)
	return err
}

// commitReconciledSaved applies what Reconcile observed in one run mutation
// and reports whether a change was saved. Each saved change gets its own
// event, written only after the run write returned: a change the write
// refused was never made, so no event says it was.
func (s *Store) commitReconciledSaved(ctx context.Context, runID seam.OpaqueID, seen []observed) (saved bool, err error) {
	noticeCtx, notices := beginAdmissionNotices(ctx)
	defer finishStandaloneNotices(notices)
	log := s.admissionLogger(noticeCtx)
	rec := &transitions{}
	err = s.mutate(runID, func(r *runDoc) error {
		rec.reset()
		saved = false
		changed := false
		for _, o := range seen {
			if s.applyObservedWithLogger(log, rec, r, o) {
				changed = true
			}
		}
		if settleHolds(r, seen) {
			changed = true
		}
		if s.settleVerdicts(rec, r) {
			changed = true
		}
		if settleImpossibleDependents(rec, r) {
			changed = true
		}
		if refreshReadyTasks(r) {
			changed = true
		}
		if len(settleStoppedTasks(r)) > 0 {
			changed = true
		}
		if refreshRunState(r) {
			changed = true
		}
		if !changed {
			return errNoChange
		}
		r.touch()
		rec.savedAt(r.Revision)
		saved = true
		return nil
	})
	if err != nil {
		// An attempted write that could not be confirmed may have landed, so
		// its changes are counted apart from ones the write refused.
		diag.UnitFrom(ctx).Count(unsavedCount("transitions", err), int64(len(rec.rows)))
		return false, err
	}
	if saved {
		// Queued, not written through the admission logger: that wrapper
		// re-checks the floor when it flushes and would drop a must-record
		// event. The real logger keeps diag's floor rule (unit_events.go).
		rows := rec.rows
		queueAdmissionNotice(noticeCtx, func() { writeTransitions(noticeCtx, s.log, runID, rows) })
	}
	return saved, nil
}
