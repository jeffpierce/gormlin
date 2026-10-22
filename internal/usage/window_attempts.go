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
	if start.IsZero() || end.IsZero() || !end.After(start) || expectedRevision == "" {
		return nil, errors.New("usage window attempts require a pinned window and revision")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM usage_revision WHERE singleton=1`).Scan(&revision); err != nil {
		return nil, err
	}
	if expectedRevision != jsonNumber(revision) {
		return nil, errors.New("usage revision changed; refresh first page")
	}
	where := []string{"admitted_ns>=?", "admitted_ns<?"}
	args := []any{start.UTC().UnixNano(), end.UTC().UnixNano()}
	filters := []struct{ column, value string }{
		{"account_id", string(filter.AccountID)}, {"route_instance_id", string(filter.RouteInstanceID)},
		{"model_binding_id", string(filter.ModelBindingID)}, {"billing_lane_id", filter.BillingLaneID},
		{"conversation_id", string(filter.ConversationID)},
	}
	for _, item := range filters {
		if item.value != "" {
			where = append(where, item.column+"=?")
			args = append(args, item.value)
		}
	}
	args = append(args, summaryWindowAttemptLimit+1)
	rows, err := tx.Query(ctx, `SELECT projection_json FROM usage_attempts WHERE `+strings.Join(where, " AND ")+` ORDER BY admitted_ns DESC,attempt_id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := make([]seam.UsageAttemptView, 0)
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(views) == summaryWindowAttemptLimit {
			return nil, errors.New("usage window exceeds 10000 attempts; narrow filters/window")
		}
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var view seam.UsageAttemptView
		if err := json.Unmarshal([]byte(raw), &view); err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return views, nil
}

func jsonNumber(value int64) string {
	return strconv.FormatInt(value, 10)
}

var _ seam.UsageWindowAttemptReader = (*Store)(nil)
