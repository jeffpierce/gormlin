package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) commitReconciled(ctx context.Context, runID seam.OpaqueID, seen []observed) error {
	noticeCtx, notices := beginAdmissionNotices(ctx)
	defer finishStandaloneNotices(notices)
	log := s.admissionLogger(noticeCtx)
	return s.mutate(runID, func(r *runDoc) error {
		changed := false
		for _, o := range seen {
			if s.applyObservedWithLogger(log, r, o) {
				changed = true
			}
		}
		if settleHolds(r, seen) {
			changed = true
		}
		if s.settleVerdictsWithLogger(log, r) {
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
		return nil
	})
}
