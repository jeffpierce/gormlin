package usage

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const summaryWindowAttemptLimit = 10000

// AttemptsInWindow is an independent current read. It cannot reconstruct a
// prior summary; coherent summary/valuation joins use CaptureSummary instead.
func (s *Store) AttemptsInWindow(ctx context.Context, filter seam.UsageFilter, start, end time.Time, expectedRevision string) ([]seam.UsageAttemptView, error) {
	if expectedRevision != "" {
		return nil, errors.New("usage revisions are not retained; capture summary and attempts together")
	}
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return nil, errors.New("usage window attempts require a pinned window")
	}
	states := s.windowAttempts(filter, start, end)
	if len(states) > summaryWindowAttemptLimit {
		return nil, errors.New("usage window exceeds 10000 attempts; narrow filters/window")
	}
	return views(states), ctx.Err()
}

func (s *Store) windowAttempts(filter seam.UsageFilter, start, end time.Time) []attemptState {
	return s.attempts.matching(func(st *attemptState) bool {
		a := st.view.Attribution
		b := a.SelectedBinding
		return !a.AdmittedAt.Before(start) && a.AdmittedAt.Before(end) &&
			(filter.AccountID == "" || filter.AccountID == b.AccountID) &&
			(filter.RouteInstanceID == "" || filter.RouteInstanceID == b.RouteInstanceID) &&
			(filter.ModelBindingID == "" || filter.ModelBindingID == b.ModelBindingID) &&
			(filter.BillingLaneID == "" || filter.BillingLaneID == a.Metadata.BillingLaneID) &&
			(filter.ConversationID == "" || filter.ConversationID == a.ConversationID)
	})
}

var _ seam.UsageWindowAttemptReader = (*Store)(nil)
