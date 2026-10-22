package usage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strconv"
	"strings"
	"time"
)

func (s *Store) Summary(ctx context.Context, q seam.UsageSummaryRequest) (seam.UsageSummaryReply, error) {
	now := time.Now().UTC()
	r := seam.UsageSummaryReply{AsOf: now, Filter: q.Filter, Buckets: []seam.UsageBucket{}, Attempts: []seam.UsageAttemptView{}, Providers: []seam.UsageGroup{}, Agents: []seam.UsageGroup{}, Sessions: []seam.UsageGroup{}, Live: seam.UsageLiveProjection{AsOf: now, Scope: "current_host", Reason: "live_producer_unavailable"}}
	w, err := resolveCalendar(q, now, time.Local)
	if err != nil {
		return r, err
	}
	r.WindowStart, r.WindowEnd, r.Timezone = w.start, w.end, w.label
	r.CalendarDate, r.CalendarTimezone = w.date, w.zone
	r.Lanes = []seam.UsageGroup{}
	limit := q.Limit
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return r, errors.New("usage page limit must be 1..100")
	}
	scope := queryScope(q.Filter, w)
	offset, err := readCursor(q, scope)
	if err != nil {
		return r, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Close()
	var revision int64
	if err = tx.QueryRow(ctx, `SELECT revision FROM usage_revision WHERE singleton=1`).Scan(&revision); err != nil {
		return r, err
	}
	r.Revision = strconv.FormatInt(revision, 10)
	if q.ExpectedRevision != "" && q.ExpectedRevision != r.Revision {
		return r, errors.New("usage revision changed; refresh first page")
	}
	where := []string{"admitted_ns>=?", "admitted_ns<?"}
	args := []any{w.start.UnixNano(), w.end.UnixNano()}
	filters := []struct{ col, value string }{{"account_id", string(q.Filter.AccountID)}, {"route_instance_id", string(q.Filter.RouteInstanceID)}, {"model_binding_id", string(q.Filter.ModelBindingID)}, {"billing_lane_id", q.Filter.BillingLaneID}, {"conversation_id", string(q.Filter.ConversationID)}}
	for _, f := range filters {
		if f.value != "" {
			where = append(where, f.col+"=?")
			args = append(args, f.value)
		}
	}
	rows, err := tx.Query(ctx, `SELECT projection_json,baseline_json,cumulative_json FROM usage_attempts WHERE `+strings.Join(where, " AND ")+` ORDER BY admitted_ns DESC,attempt_id DESC LIMIT 10001`, args...)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	groups := map[string]int{}
	providers, agents, sessions := newGroupProjection(), newGroupProjection(), newGroupProjection()
	lanes := newGroupProjection()
	nativeCoverage := newNativeTokenCoverage()
	count := 0
	for rows.Next() {
		if err = ctx.Err(); err != nil {
			return r, err
		}
		var raw string
		var baseline, cumulative sql.NullString
		if err = rows.Scan(&raw, &baseline, &cumulative); err != nil {
			return r, err
		}
		count++
		if count > 10000 {
			return r, errors.New("usage window exceeds 10000 attempts; narrow filters/window")
		}
		var v seam.UsageAttemptView
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return r, err
		}
		if err = nativeCoverage.add(v, baseline, cumulative); err != nil {
			return r, err
		}
		if err = accumulate(&r.Totals, v); err != nil {
			return r, err
		}
		if err = addBucket(&r.Buckets, groups, v); err != nil {
			return r, err
		}
		if err = providers.add(&r.Providers, v.Attribution.Metadata.VendorID, v); err != nil {
			return r, err
		}
		if err = agents.add(&r.Agents, string(v.Attribution.StandingAgentID), v); err != nil {
			return r, err
		}
		if err = sessions.add(&r.Sessions, string(v.Attribution.ConversationID), v); err != nil {
			return r, err
		}
		if err = lanes.add(&r.Lanes, v.Attribution.Metadata.IntendedClass, v); err != nil {
			return r, err
		}
		if count > offset && len(r.Attempts) < limit {
			r.Attempts = append(r.Attempts, v)
		}
	}
	if err = rows.Err(); err != nil {
		return r, err
	}
	if offset > count {
		return r, errors.New("usage cursor exceeds result count")
	}
	if offset+len(r.Attempts) < count {
		r.NextCursor = writeCursor(offset+len(r.Attempts), scope)
	}
	nativeCoverage.apply(&r)
	s.log.Info("usage: summary read", "module", "usage", "revision", r.Revision, "attempts", count, "page_count", len(r.Attempts), "timezone", r.Timezone, "calendar_date", r.CalendarDate, "calendar_timezone", r.CalendarTimezone, "window_start", r.WindowStart, "window_end", r.WindowEnd, "window_hours", r.WindowEnd.Sub(r.WindowStart).Hours(), "provider_groups", len(r.Providers), "agent_groups", len(r.Agents), "session_groups", len(r.Sessions))
	return r, nil
}

type usageCursor struct {
	Offset int    `json:"offset"`
	Scope  string `json:"scope"`
}

func queryScope(filter seam.UsageFilter, w calendarWindow) string {
	raw, _ := json.Marshal(struct {
		Filter     seam.UsageFilter
		Start, End time.Time
	}{filter, w.start, w.end})
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func readCursor(q seam.UsageSummaryRequest, scope string) (int, error) {
	if q.Cursor == "" {
		return 0, nil
	}
	if q.ExpectedRevision == "" {
		return 0, errors.New("usage pagination requires revision")
	}
	raw, err := base64.RawURLEncoding.DecodeString(q.Cursor)
	if err != nil {
		return 0, errors.New("invalid usage cursor")
	}
	var c usageCursor
	if json.Unmarshal(raw, &c) != nil || c.Scope != scope || c.Offset < 0 || c.Offset > 10000 {
		return 0, errors.New("usage cursor scope changed; refresh first page")
	}
	return c.Offset, nil
}
func writeCursor(offset int, scope string) string {
	raw, _ := json.Marshal(usageCursor{offset, scope})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func accumulate(t *seam.UsageTotals, v seam.UsageAttemptView) error {
	t.Attempts++
	accumulateTokenCoverage(&t.TokenCoverage, v)
	t.UnknownBillingAttempts++
	if v.Attribution.Historical || (v.EffectAt != nil && v.DispatchedAt == nil) {
		t.UncertainCalls++
		t.Calls = nil
	} else if t.UncertainCalls == 0 {
		if t.Calls == nil {
			calls := 0
			t.Calls = &calls
		}
		if v.DispatchedAt != nil {
			*t.Calls = *t.Calls + 1
		}
	}
	if v.EffectAt != nil {
		t.EffectAttempts++
	}
	if v.Attribution.Historical {
		t.HistoricalAttempts++
	}
	switch v.Coverage {
	case "complete":
		t.CompleteAttempts++
	case "partial":
		t.PartialAttempts++
	default:
		t.UnknownAttempts++
	}
	return addCounters(&t.Counters, v.Counters)
}
func bucketFor(v seam.UsageAttemptView) seam.UsageBucket {
	a := v.Attribution
	b := a.SelectedBinding
	return seam.UsageBucket{VendorID: a.Metadata.VendorID, AccountID: b.AccountID, AccountLabel: a.Metadata.AccountLabel, RouteInstanceID: b.RouteInstanceID, RouteGeneration: b.RouteGeneration, RouteTypeID: b.RouteTypeID, ModelBindingID: b.ModelBindingID, VendorModelID: b.VendorModelID, BillingLaneID: a.Metadata.BillingLaneID, IntendedClass: a.Metadata.IntendedClass, BillingEvidenceClass: "unknown"}
}
