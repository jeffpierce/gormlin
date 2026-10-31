package jobs

import (
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// KindCommand is the jobs-home kind this package owns, for the lifecycle owner table.
const KindCommand = Kind

// JobDropped forgets an archived or deleted command job's in-process control
// progress and pending result delivery. Only a terminal job can leave the
// active view, so nothing live is cut off.
func (s *Store) JobDropped(id string) {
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
		if target.JobID == seam.OpaqueID(id) {
			delete(s.outbox, resultID)
			delete(s.outboxByJob, target)
		}
	}
	s.log.Info("command job dropped from memory", "module", "jobs", "job_id", id)
}

// JobRestored has nothing to load: command jobs are read from their file on
// demand and only non-terminal ones are tracked in memory.
func (s *Store) JobRestored(jobfiles.Job) error { return nil }
