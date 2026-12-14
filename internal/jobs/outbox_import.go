package jobs

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetLegacyJobWakeImporter connects pre-queue enrollments to the inbox owner.
func (s *Store) SetLegacyJobWakeImporter(importWake func(context.Context, seam.JobResultOutboxRecord) error) {
	s.resolutionMu.Lock()
	s.importWake = importWake
	s.resolutionMu.Unlock()
}

func (s *Store) importLegacyJobWake(ctx context.Context, row seam.JobResultOutboxRecord) error {
	s.resolutionMu.RLock()
	restore := s.importWake
	s.resolutionMu.RUnlock()
	if restore == nil {
		return nil
	}
	release := s.claimRebuild(row.Result.Source.JobID)
	if release == nil {
		return nil
	}
	defer release()
	// A concurrent restore may have finished the transfer since the list was captured.
	s.mu.Lock()
	_, current, err := s.retainedOutboxRow(row)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if current.InboxItemID != "" || current.State != seam.JobResultEnrolled {
		return nil
	}
	return restore(ctx, current)
}
