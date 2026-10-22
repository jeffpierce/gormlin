package usage

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type moneyPolicyCapture struct {
	summary seam.MoneyPolicySummary
	views   []seam.UsageAttemptView
}

type moneyPolicyGapCount struct {
	count   int
	samples []seam.OpaqueID
}

func (s *Store) SetMoneyPolicyValuator(value func(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error)) {
	s.moneyValuator = value
}

func (s *Store) MoneyPolicySummary(ctx context.Context, q seam.MoneyPolicyQuery) (seam.MoneyPolicySummary, error) {
	asOf := time.Now().UTC()
	captured := moneyPolicyCapture{summary: seam.MoneyPolicySummary{MoneyPolicyQuery: q, AsOf: asOf, Amount: nil, ValuedSubtotal: "0", Gaps: []seam.MoneyPolicyGap{}, EstimateReferences: []seam.MoneyPolicyEstimateReference{}}}
	if !validMoneyPolicyQuery(q) {
		return captured.summary, errors.New("money policy summary requires an exact scope, positive UTC window and valid currency")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return captured.summary, err
	}
	captured, captureErr := s.captureMoneyPolicyTx(ctx, tx, q, asOf)
	closeErr := tx.Close()
	if captureErr != nil {
		return captured.summary, captureErr
	}
	if closeErr != nil {
		return captured.summary, closeErr
	}
	return s.valueMoneyPolicyCapture(ctx, captured)
}

// captureMoneyPolicyTx reads one exact admission-window snapshot. The caller
// closes its read transaction before handing views to the pricing authority.
func (s *Store) captureMoneyPolicyTx(ctx context.Context, tx usageQueryer, q seam.MoneyPolicyQuery, asOf time.Time) (moneyPolicyCapture, error) {
	started := time.Now()
	out := moneyPolicyCapture{summary: seam.MoneyPolicySummary{MoneyPolicyQuery: q, AsOf: asOf.UTC(), ValuedSubtotal: "0", Gaps: []seam.MoneyPolicyGap{}, EstimateReferences: []seam.MoneyPolicyEstimateReference{}}}
	if !validMoneyPolicyQuery(q) {
		return out, errors.New("money policy summary requires an exact scope, positive UTC window and valid currency")
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if err := tx.QueryRow(ctx, `SELECT revision FROM usage_revision WHERE singleton=1`).Scan(&out.summary.Revision); err != nil {
		return out, err
	}
	gaps := map[string]*moneyPolicyGapCount{}
	if q.Scope.IntendedClass != "metered-api" {
		addMoneyPolicyGap(gaps, "not_metered_api", "")
		out.summary.Gaps = finishMoneyPolicyGaps(gaps)
		return out, nil
	}
	effectiveEnd := q.WindowEnd
	if asOf.Before(effectiveEnd) {
		effectiveEnd = asOf.UTC()
	}
	if !effectiveEnd.After(q.WindowStart) {
		zero := "0"
		out.summary.Amount, out.summary.Complete = &zero, true
		return out, nil
	}
	query, args := moneyPolicyCandidates(q, effectiveEnd)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var id, raw string
		var admitted int64
		if err := rows.Scan(&id, &raw, &admitted); err != nil {
			return out, err
		}
		if out.summary.ScannedAttempts == moneyPolicyCandidateLimit {
			out.summary.HasMore = true
			addMoneyPolicyGap(gaps, "candidate_bound", seam.OpaqueID(id))
			break
		}
		out.summary.ScannedAttempts++
		var view seam.UsageAttemptView
		if err := json.Unmarshal([]byte(raw), &view); err != nil {
			addMoneyPolicyGap(gaps, "invalid_attempt_record", seam.OpaqueID(id))
			continue
		}
		if view.Attribution.AttemptID == "" || view.Attribution.AttemptID != seam.OpaqueID(id) || view.Attribution.OperationID == "" {
			addMoneyPolicyGap(gaps, "ambiguous_attempt_identity", seam.OpaqueID(id))
			continue
		}
		admittedAt := time.Unix(0, admitted).UTC()
		if view.Attribution.AdmittedAt.IsZero() || !view.Attribution.AdmittedAt.Equal(admittedAt) ||
			view.Attribution.AdmittedAt.Before(q.WindowStart) || !view.Attribution.AdmittedAt.Before(effectiveEnd) {
			addMoneyPolicyGap(gaps, "admission_window_unqualified", seam.OpaqueID(id))
			continue
		}
		if !sameScope(view.Attribution, q.Scope) {
			reason := "attempt_scope_unqualified"
			if view.Attribution.Historical {
				reason = "historical_scope_unqualified"
			}
			addMoneyPolicyGap(gaps, reason, seam.OpaqueID(id))
			continue
		}
		if view.Attribution.Metadata.IntendedClass != "metered-api" {
			addMoneyPolicyGap(gaps, "attempt_not_metered_api", seam.OpaqueID(id))
			continue
		}
		if view.NoEffectQualified {
			if view.EffectAt != nil {
				addMoneyPolicyGap(gaps, "no_effect_attempt_has_possible_effect", seam.OpaqueID(id))
				continue
			}
			out.summary.NoEffectAttempts++
			continue
		}
		if view.FinishedAt == nil {
			addMoneyPolicyGap(gaps, "possible_effect_attempt_open", seam.OpaqueID(id))
		}
		out.views = append(out.views, view)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	out.summary.Gaps = finishMoneyPolicyGaps(gaps)
	s.log.Info("usage: money policy capture", "module", "usage", "account_id", q.Scope.AccountID,
		"route_instance_id", q.Scope.RouteInstanceID, "model_binding_id", q.Scope.ModelBindingID,
		"vendor_model_id", q.Scope.VendorModelID, "execution_mode", q.Scope.ExecutionMode,
		"billing_lane_id", q.Scope.BillingLaneID, "intended_class", q.Scope.IntendedClass,
		"currency", q.Currency, "window_start", q.WindowStart, "window_end", q.WindowEnd,
		"as_of", out.summary.AsOf, "revision", out.summary.Revision,
		"scanned_attempts", out.summary.ScannedAttempts, "candidate_views", len(out.views),
		"no_effect_attempts", out.summary.NoEffectAttempts, "has_more", out.summary.HasMore,
		"gap_reasons", moneyPolicyGapReasons(out.summary.Gaps), "capture_duration_ms", time.Since(started).Milliseconds())
	return out, nil
}

func addMoneyPolicyGap(gaps map[string]*moneyPolicyGapCount, reason string, id seam.OpaqueID) {
	gap := gaps[reason]
	if gap == nil {
		gap = &moneyPolicyGapCount{}
		gaps[reason] = gap
	}
	if id != "" {
		gap.count++
		if len(gap.samples) < 5 {
			gap.samples = append(gap.samples, id)
		}
	}
}

func finishMoneyPolicyGaps(gaps map[string]*moneyPolicyGapCount) []seam.MoneyPolicyGap {
	return finishMoneyPolicyGapsSorted(gaps)
}

var _ seam.MoneyPolicyReader = (*Store)(nil)
