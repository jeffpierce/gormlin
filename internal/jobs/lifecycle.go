package jobs

import (
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// KindCommand is the jobs-home kind this package owns, for the lifecycle owner table.
const KindCommand = Kind

// JobDropped forgets an archived or deleted command job's in-process control
// progress. Archive preserves owed detached results; explicit Delete removes them.
// Only a terminal job can leave the
// active view, so nothing live is cut off.
func (s *Store) JobDropped(id string, deleted bool) error {
	notify, err := s.JobDroppedDeferred(id, deleted)
	if notify != nil {
		notify()
	}
	return err
}

// JobDroppedDeferred changes the owner projection synchronously, but leaves
// its diagnostic to the composing lifecycle owner after that owner's locks.
func (s *Store) JobDroppedDeferred(id string, deleted bool) (func(), error) {
	if deleted {
		s.forgetArchived(id) // a deleted archived job leaves the job list's memory now, not at the next warm-up
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for target := range s.active {
		if target.JobID == seam.OpaqueID(id) {
			delete(s.active, target)
		}
	}
	for target := range s.actions {
		if target.JobID == seam.OpaqueID(id) {
			delete(s.actions, target)
		}
	}
	for target, resultID := range s.outboxByJob {
		if deleted && target.JobID == seam.OpaqueID(id) {
			delete(s.outbox, resultID)
			delete(s.outboxByJob, target)
		}
	}
	return func() {
		// DEBUG: the lifecycle's own receipt (and jobfiles' "job deleted") already says what happened to this job.
		s.log.Debug("command job dropped from memory", "module", "jobs", "job_id", id, "deleted", deleted)
	}, nil
}

// JobRestored has nothing to load: command jobs are read from their file on
// demand and only non-terminal ones are tracked in memory.
func (s *Store) JobRestored(jobfiles.Job) error { return nil }
