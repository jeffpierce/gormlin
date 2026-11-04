package usage

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetAttemptChangeObserver composes the post-commit projection consumer before
// the store is shared. It never participates in provider admission or rollback.
func (s *Store) SetAttemptChangeObserver(observer seam.UsageAttemptChangeObserver) {
	if s != nil {
		s.attemptObserver = observer
	}
}

func (s *Store) notifyAttemptChange(ctx context.Context, attempt seam.OpaqueID) {
	s.changed()
	if s.attemptObserver == nil {
		return
	}
	if err := s.attemptObserver(ctx, attempt); err != nil && ctx.Err() == nil {
		s.log.Warn("usage post-commit observer failed", "effect", "the usage was committed, but the live attempt view was not told and may be stale", "module", "usage", "attempt_id", attempt,
			"usage_committed", true, "cause_type", fmt.Sprintf("%T", err))
	}
}
