package dag

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const terminalWorktreeRetryDelay = 30 * time.Second

func (s *Store) scheduleTerminalCleanupRetry(runID seam.OpaqueID) {
	if s.lifetime == nil || s.lifetime.Err() != nil {
		return
	}
	s.cleanupMu.Lock()
	if s.cleanupScheduled == nil {
		s.cleanupScheduled = make(map[seam.OpaqueID]bool)
	}
	if s.cleanupScheduled[runID] {
		s.cleanupMu.Unlock()
		return
	}
	s.cleanupScheduled[runID] = true
	delay := s.cleanupRetryDelay
	if delay <= 0 {
		delay = terminalWorktreeRetryDelay
	}
	s.cleanupMu.Unlock()
	s.log.InfoContext(s.lifetime, "DAG terminal worktree cleanup retry scheduled", "module", "dag", "run_id", runID,
		"retry_in_ms", delay.Milliseconds(), "cause", "cleanup_pending")
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-s.lifetime.Done():
		case <-timer.C:
			if err := s.cleanupTerminalRun(s.lifetime, runID); err != nil && !taskAdmissionBusy(err) {
				s.log.InfoContext(s.lifetime, "DAG terminal worktree cleanup retry deferred", "module", "dag", "run_id", runID, "cause", err.Error())
			}
		}
		s.cleanupMu.Lock()
		delete(s.cleanupScheduled, runID)
		s.cleanupMu.Unlock()
		if s.lifetime.Err() == nil && s.runHasCleanupTarget(runID) {
			s.scheduleTerminalCleanupRetry(runID)
		}
	}()
}

func (s *Store) runHasCleanupTarget(runID seam.OpaqueID) bool {
	run, err := s.copyRun(runID)
	if err != nil {
		return false
	}
	for _, task := range run.Tasks {
		for _, attempt := range task.Attempts {
			if !terminalAttempt(attempt.State) || attempt.Worktree == nil || attempt.AdmissionPending != nil {
				continue
			}
			wt := attempt.Worktree
			if wt.State == "removed" || wt.State == "retained_dirty" || wt.State == "empty" {
				continue
			}
			if attempt.State == "completed" && (wt.State == "active" || wt.State == "offered" || wt.State == "offer_failed") {
				continue
			}
			return true
		}
	}
	return false
}
