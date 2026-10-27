package usage

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const summaryWindowAttemptLimit = 10000

// AttemptsInWindow reads the normalized attempts behind a pinned summary
// window. It is separate from Summary's bounded detail page so full-window
// estimates cannot silently omit later pages.
func (s *Store) AttemptsInWindow(ctx context.Context, filter seam.UsageFilter, start, end time.Time, expectedRevision string) ([]seam.UsageAttemptView, error) {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return nil, errors.New("usage window attempts require a pinned window")
	}
	states := s.attempts.matching(func(st *attemptState) bool {
		a := st.view.Attribution
		b := a.SelectedBinding
		return !a.AdmittedAt.Before(start) && a.AdmittedAt.Before(end) &&
			(filter.AccountID == "" || filter.AccountID == b.AccountID) &&
			(filter.RouteInstanceID == "" || filter.RouteInstanceID == b.RouteInstanceID) &&
			(filter.ModelBindingID == "" || filter.ModelBindingID == b.ModelBindingID) &&
			(filter.BillingLaneID == "" || filter.BillingLaneID == a.Metadata.BillingLaneID) &&
			(filter.ConversationID == "" || filter.ConversationID == a.ConversationID)
	})
	if len(states) > summaryWindowAttemptLimit {
		return nil, errors.New("usage window exceeds 10000 attempts; narrow filters/window")
	}
	return views(states), ctx.Err()
}

func jsonNumber(value int64) string {
	return strconv.FormatInt(value, 10)
}

var _ seam.UsageWindowAttemptReader = (*Store)(nil)
