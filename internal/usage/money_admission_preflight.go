package usage

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type moneyAdmissionObservation struct {
	selections    []moneyRuleSelection
	authorization *seam.PolicyAdmissionAuthorization
	summaries     map[string]seam.MoneyPolicySummary
	revision      int64
	reason        string
}

// No pricing call runs under a usage transaction. Its immutable captured
// measurements are requalified in the writer before they can cause a hold.
func (s *Store) preflightMoneyAdmission(ctx context.Context, a seam.UsageAttribution, p *seam.PolicyParkPreparation) (*moneyAdmissionObservation, error) {
	if !s.requirePolicy {
		return nil, nil
	}
	out := &moneyAdmissionObservation{summaries: map[string]seam.MoneyPolicySummary{}}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		out.reason = "money_snapshot_unavailable"
		s.logMoneyPreflightCause(a, out.reason, nil, err)
		return out, moneyContextError(ctx, err)
	}
	captures, err := s.captureMoneyAdmission(ctx, tx, a, p, out)
	closeErr := tx.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		out.reason = "money_preflight_unavailable"
		s.logMoneyPreflightCause(a, out.reason, nil, err)
		return out, moneyContextError(ctx, err)
	}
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

func (s *Store) captureMoneyAdmission(ctx context.Context, tx *ledger.ReadTx, a seam.UsageAttribution, p *seam.PolicyParkPreparation, out *moneyAdmissionObservation) ([]moneyPolicyCapture, error) {
	if p != nil && s.policyAdmission != nil {
		if s.policyAdmission.Preview == nil {
			out.reason = "policy_admission_preview_unavailable"
			return nil, nil
		}
		auth, err := s.policyAdmission.Preview(ctx, tx, a, *p)
		if err != nil {
			return nil, err
		}
		out.authorization = auth
	}
	if err := tx.QueryRow(ctx, `SELECT revision FROM usage_revision WHERE singleton=1`).Scan(&out.revision); err != nil {
		return nil, err
	}
	selections, _, reason, err := moneyPolicyRulesTx(ctx, tx, a, out.authorization)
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
		captured, err := s.captureMoneyPolicyTx(ctx, tx, moneyRuleQuery(selection.rule), time.Now().UTC())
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

func (o *moneyAdmissionObservation) applicable(ctx context.Context, tx *ledger.WriteTx, selections []moneyRuleSelection, auth *seam.PolicyAdmissionAuthorization) (string, error) {
	if o == nil {
		return "money_snapshot_unavailable", nil
	}
	if o.reason != "" {
		return o.reason, nil
	}
	if !reflect.DeepEqual(o.selections, selections) {
		return "money_effective_rules_changed", nil
	}
	if !reflect.DeepEqual(o.authorization, auth) {
		return "money_authorization_changed", nil
	}
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM usage_revision WHERE singleton=1`).Scan(&revision); err != nil {
		return "money_usage_revision_unavailable", err
	}
	if revision != o.revision {
		return "money_usage_revision_changed", nil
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
