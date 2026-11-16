package usage

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type moneyAdmissionObservation struct {
	selections    []moneyRuleSelection
	authorization *seam.PolicyAdmissionAuthorization
	summaries     map[string]seam.MoneyPolicySummary
	captures      []moneyPolicyCapture
	reason        string
}

var errMoneyAdmissionChanged = errors.New("money admission capture changed; recapture before admission")

// No pricing call runs under the usage lock. Its immutable captured
// measurements are requalified under the lock before they can cause a hold.
func (s *Store) preflightMoneyAdmission(ctx context.Context, a seam.UsageAttribution, p *seam.PolicyParkPreparation) (*moneyAdmissionObservation, error) {
	if !s.requirePolicy {
		return nil, nil
	}
	out := &moneyAdmissionObservation{summaries: map[string]seam.MoneyPolicySummary{}}
	captures, err := s.captureMoneyAdmission(ctx, a, p, out)
	if err != nil {
		out.reason = "money_preflight_unavailable"
		s.logMoneyPreflightCause(a, out.reason, nil, err)
		return out, moneyContextError(ctx, err)
	}
	out.captures = captures
	for _, captured := range captures {
		summary, valueErr := s.valueMoneyPolicyCapture(ctx, captured)
		if valueErr != nil {
			if err := moneyContextError(ctx, valueErr); err != nil {
				return out, err
			}
			s.logMoneyPreflightCause(a, "money_valuation_unavailable", &captured.summary, valueErr)
			continue
		}
		out.summaries[moneyObservationKey(summary.MoneyPolicyQuery)] = summary
	}
	return out, nil
}

func (s *Store) captureMoneyAdmission(ctx context.Context, a seam.UsageAttribution, p *seam.PolicyParkPreparation, out *moneyAdmissionObservation) ([]moneyPolicyCapture, error) {
	if p != nil && s.policyAdmission != nil {
		if s.policyAdmission.Preview == nil {
			out.reason = "policy_admission_preview_unavailable"
			return nil, nil
		}
		auth, err := s.policyAdmission.Preview(ctx, a, *p)
		if err != nil {
			return nil, err
		}
		out.authorization = cloneUsageData(auth)
	}
	selections, _, reason, err := s.moneyPolicyRules(ctx, a, out.authorization)
	if err != nil {
		return nil, err
	}
	out.selections = selections
	if reason != "" && len(selections) == 0 {
		return nil, nil
	}
	captures := make([]moneyPolicyCapture, 0, len(selections))
	for _, selection := range selections {
		if selection.reason != "" {
			continue
		}
		captured, err := s.captureMoneyPolicy(ctx, moneyRuleQuery(selection.rule, a.AdmittedAt), time.Now().UTC())
		if err != nil {
			return nil, err
		}
		captures = append(captures, captured)
	}
	return captures, nil
}

func moneyObservationKey(q seam.MoneyPolicyQuery) string {
	raw, _ := json.Marshal(q)
	return string(raw)
}

func (o *moneyAdmissionObservation) applicable(ctx context.Context, b *book, selections []moneyRuleSelection, auth *seam.PolicyAdmissionAuthorization) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if o == nil {
		return "money_snapshot_unavailable", nil
	}
	if o.reason != "" {
		return o.reason, nil
	}
	if !reflect.DeepEqual(o.selections, selections) {
		return "money_effective_rules_changed", errMoneyAdmissionChanged
	}
	if !reflect.DeepEqual(o.authorization, auth) {
		return "money_authorization_changed", errMoneyAdmissionChanged
	}
	// Re-evaluate the same candidate predicate at the current boundary, so
	// arrivals after capture are included. Unrelated accounts/models cannot
	// invalidate a reached selected ceiling. No pricing runs under opMu.
	for _, captured := range o.captures {
		q := captured.summary.MoneyPolicyQuery
		end := moneyEffectiveEnd(q, time.Now().UTC())
		current := views(b.matching(func(st *attemptState) bool {
			return moneyCandidate(st.view.Attribution, q, end)
		}))
		if !reflect.DeepEqual(captured.candidates, current) {
			return "money_relevant_usage_changed", errMoneyAdmissionChanged
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	return "", nil
}

func (s *Store) logMoneyPreflightCause(a seam.UsageAttribution, reason string, summary *seam.MoneyPolicySummary, err error) {
	var currency, revision any
	if summary != nil {
		currency, revision = summary.Currency, summary.Revision
	}
	s.log.Info("usage: money preflight unavailable", "module", "usage", "operation_id", a.OperationID,
		"attempt_id", a.AttemptID, "config_revision", a.ConfigRevision, "reason", reason,
		"currency", currency, "usage_revision", revision, "cause_type", policyCauseType(err), "ordinary_dispatch_permitted", true)
}
