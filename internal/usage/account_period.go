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
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.UsageScopeSnapshot{}, err
	}
	defer tx.Close()
	snapshot := seam.UsageScopeSnapshot{AccountID: q.AccountID, VendorID: q.VendorID,
		WindowStart: q.WindowStart.UTC(), WindowEnd: q.WindowEnd.UTC(), CapturedAt: time.Now().UTC()}
	var revision int64
	if err = tx.QueryRow(ctx, `SELECT revision FROM usage_revision WHERE singleton=1`).Scan(&revision); err != nil {
		return seam.UsageScopeSnapshot{}, err
	}
	snapshot.UsageRevision = strconv.FormatInt(revision, 10)
	var afterNS int64
	var afterID string
	hasAfter := false
	for {
		if err = ctx.Err(); err != nil {
			return seam.UsageScopeSnapshot{}, err
		}
		query := `SELECT admitted_ns,attempt_id,projection_json FROM usage_attempts
			WHERE account_id=? AND admitted_ns>=? AND admitted_ns<?`
		args := []any{string(q.AccountID), q.WindowStart.UnixNano(), q.WindowEnd.UnixNano()}
		if hasAfter {
			query += ` AND (admitted_ns<? OR (admitted_ns=? AND attempt_id<?))`
			args = append(args, afterNS, afterNS, afterID)
		}
		query += ` ORDER BY admitted_ns DESC,attempt_id DESC LIMIT ?`
		args = append(args, accountPeriodBatchSize)
		rows, queryErr := tx.Query(ctx, query, args...)
		if queryErr != nil {
			return seam.UsageScopeSnapshot{}, queryErr
		}
		batch := make([]seam.UsageAttemptView, 0, accountPeriodBatchSize)
		scanned := 0
		for rows.Next() {
			var admitted int64
			var id, raw string
			if err = rows.Scan(&admitted, &id, &raw); err != nil {
				_ = rows.Close()
				return seam.UsageScopeSnapshot{}, err
			}
			afterNS, afterID, hasAfter = admitted, id, true
			scanned++
			var view seam.UsageAttemptView
			if err = json.Unmarshal([]byte(raw), &view); err != nil {
				_ = rows.Close()
				return seam.UsageScopeSnapshot{}, fmt.Errorf("usage account-period projection %s: %w", id, err)
			}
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
		rowsErr := rows.Err()
		closeErr := rows.Close()
		if rowsErr != nil {
			return seam.UsageScopeSnapshot{}, rowsErr
		}
		if closeErr != nil && !errors.Is(closeErr, sql.ErrTxDone) {
			return seam.UsageScopeSnapshot{}, closeErr
		}
		if len(batch) > 0 {
			if err = consume(batch); err != nil {
				return seam.UsageScopeSnapshot{}, err
			}
		}
		if scanned < accountPeriodBatchSize {
			return snapshot, nil
		}
	}
}

func utc(value time.Time) bool { return !value.IsZero() && value.Location() == time.UTC }
