package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const accountPeriodBatchSize = 256

// CaptureAccountPeriod streams canonical account attempts from a single read
// transaction. It intentionally has no summary API's 10,000-row ceiling.
func (s *Store) CaptureAccountPeriod(ctx context.Context, q seam.UsageAccountPeriodQuery, consume func([]seam.UsageAttemptView) error) (seam.UsageScopeSnapshot, error) {
	if q.AccountID == "" || q.VendorID == "" || consume == nil || !utc(q.WindowStart) || !utc(q.WindowEnd) || !q.WindowEnd.After(q.WindowStart) {
		return seam.UsageScopeSnapshot{}, errors.New("usage account-period capture requires exact account, vendor, and nonempty UTC bounds")
	}
	snapshot := seam.UsageScopeSnapshot{AccountID: q.AccountID, VendorID: q.VendorID,
		WindowStart: q.WindowStart.UTC(), WindowEnd: q.WindowEnd.UTC(), CapturedAt: time.Now().UTC()}
	// The book is read once; the snapshot is that moment (no revision counter).
	states := s.attempts.matching(func(st *attemptState) bool {
		at := st.view.Attribution.AdmittedAt
		return !at.Before(q.WindowStart) && at.Before(q.WindowEnd) && st.view.Attribution.SelectedBinding.AccountID == q.AccountID
	})
	for start := 0; start < len(states); start += accountPeriodBatchSize {
		if err := ctx.Err(); err != nil {
			return seam.UsageScopeSnapshot{}, err
		}
		end := min(start+accountPeriodBatchSize, len(states))
		batch := make([]seam.UsageAttemptView, 0, end-start)
		for _, st := range states[start:end] {
			view := st.view
			accountID := view.Attribution.SelectedBinding.AccountID
			if route := view.Attribution.SelectedRouteModel; route != nil {
				accountID = route.AccountID
			}
			if accountID == "" || accountID != q.AccountID {
				snapshot.MismatchedAccountAttempts++
				continue
			}
			if view.Attribution.Metadata.VendorID != q.VendorID {
				snapshot.MismatchedVendorAttempts++
				continue
			}
			snapshot.Attempts++
			batch = append(batch, view)
		}
		if len(batch) > 0 {
			if err := consume(batch); err != nil {
				return seam.UsageScopeSnapshot{}, err
			}
		}
	}
	s.log.Debug("usage: account period captured", "module", "usage", "account_id", q.AccountID, "attempts", snapshot.Attempts)
	return snapshot, nil
}

func utc(value time.Time) bool { return !value.IsZero() && value.Location() == time.UTC }
