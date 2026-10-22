package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	policyAllowed       = "allowed"
	policyHeld          = "held"
	policyUnavailable   = "unavailable"
	policyNotConfigured = "not_configured"
	policyOutsideWindow = "outside_window"
	policyUnguarded     = "ungoverned"
)

type occupancy struct {
	occupied, possibleEffect, reserved, held, released int64
	unknown                                            bool
}

func existingAttempt(ctx context.Context, tx usageQueryer, a seam.UsageAttribution) (bool, error) {
	var raw string
	err := tx.QueryRow(ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id=?`, string(a.AttemptID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	var v seam.UsageAttemptView
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return true, err
	}
	if !reflect.DeepEqual(v.Attribution, a) {
		return true, &AdmissionError{Cause: errors.New("usage attempt identity conflicts with retained attribution"), retained: true}
	}
	if v.PolicyDecision != nil && v.PolicyDecision.Outcome == policyHeld {
		return true, newAdmissionError(typedPolicy(seam.CodeRequestLimit, "The request limit is reached for this connection and period.", "retained_request_limit"), &v, true)
	}
	if v.TimePolicyDecision != nil && v.TimePolicyDecision.Outcome == timePolicyHeld {
		return true, newAdmissionError(typedPolicy(seam.CodeTimeLimit, "The elapsed-time limit is reached for this connection and period.", "retained_elapsed_limit"), &v, true)
	}
	if v.MoneyPolicyDecision != nil && v.MoneyPolicyDecision.Outcome == "held" {
		return true, newAdmissionError(typedPolicy(seam.CodeMoneyLimit, "The estimated-money limit is reached for this connection and period.", "retained_money_limit"), &v, true)
	}
	if v.PolicyDecision != nil && v.PolicyDecision.Outcome == policyUnavailable {
		return true, newAdmissionError(typedPolicy(seam.CodePolicyUnavailable, "The request policy decision is retained and provider dispatch is not repeated.", "retained_policy_unavailable"), &v, true)
	}
	// An exact retry is an idempotency read, not a successful re-admission:
	// the retained attempt is evidence that provider dispatch must not repeat.
	return true, newAdmissionError(errors.New("usage attempt already exists; idempotency replay retained and provider dispatch refused"), &v, true)
}

func revisionNumber(r seam.ConfigRevision) (uint64, error) {
	if r.IsZero() {
		return 0, errors.New("configuration revision is missing")
	}
	n, err := strconv.ParseUint(r.String(), 10, 64)
	if err != nil || n == 0 {
		return 0, errors.New("configuration revision is not a positive integer")
	}
	return n, nil
}

func typedPolicy(code seam.Code, message, cause string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction, Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/usage", Type: cause}}
}

// policyCauseType preserves a bounded diagnostic category without logging the
// underlying database/configuration error text.
func policyCauseType(err error) string {
	if err == nil {
		return ""
	}
	for errors.Unwrap(err) != nil {
		err = errors.Unwrap(err)
	}
	if errors.Is(err, context.Canceled) {
		return "context_canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "context_deadline"
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "record_missing"
	}
	t := reflect.TypeOf(err)
	if t == nil {
		return "unknown_error"
	}
	name := t.String()
	if len(name) > 96 {
		return "other_error"
	}
	return name
}
func (s *Store) policyDecision(ctx context.Context, tx *ledger.WriteTx, a seam.UsageAttribution) (seam.RequestPolicyDecision, bool, string, error) {
	return s.policyDecisionWithAuthorization(ctx, tx, a, nil)
}

func (s *Store) policyDecisionWithAuthorization(ctx context.Context, tx *ledger.WriteTx, a seam.UsageAttribution, auth *seam.PolicyAdmissionAuthorization) (seam.RequestPolicyDecision, bool, string, error) {
	now := a.AdmittedAt.UTC()
	d := seam.RequestPolicyDecision{DecisionID: seam.NewOpaqueID(), AttemptID: a.AttemptID, ConfigRevision: a.ConfigRevision, Outcome: policyUnguarded, CreatedAt: now}
	if !s.requirePolicy {
		return d, false, "", nil
	}
	revision, err := revisionNumber(a.ConfigRevision)
	if err != nil {
		d.Outcome = policyUnavailable
		return d, false, "policy_revision_missing", errors.New("configuration revision missing")
	}
	snapshot, err := config.ReadRevisionTx(ctx, tx, revision)
	if err != nil {
		d.Outcome = policyUnavailable
		return d, false, "policy_snapshot_unavailable", err
	}
	if err := validatePolicyAttemptSelection(ctx, tx, snapshot.Config, a, auth); err != nil {
		d.Outcome = policyUnavailable
		return d, false, "binding_scope_unqualified", err
	}
	countRules, _, _, overrideRevisions, authorizationReason := overlayPolicyAuthorization(a, snapshot.Config.RequestLimits, snapshot.Config.TimeLimits, snapshot.Config.MoneyLimits, auth)
	selected, configured, unavailable := selectCountPolicyRule(a, countRules, now)
	if unavailable != "" {
		d.Outcome = policyUnavailable
		if selected != nil {
			d.PolicyID, d.Rule = selected.PolicyID, selected
			d.ConfigRevision = authorizedRuleRevision(overrideRevisions, false, selected.PolicyID, a.ConfigRevision)
		}
		return d, false, unavailable, errors.New(unavailable)
	}
	if selected == nil {
		if authorizationReason != "" {
			d.Outcome = policyUnavailable
			return d, false, authorizationReason, errors.New(authorizationReason)
		}
		if configured {
			d.Outcome = policyOutsideWindow
		} else {
			d.Outcome = policyNotConfigured
		}
		return d, false, "", nil
	}
	d.PolicyID = selected.PolicyID
	d.Rule = selected
	d.ConfigRevision = authorizedRuleRevision(overrideRevisions, false, selected.PolicyID, a.ConfigRevision)
	counts, err := s.countOccupancy(ctx, tx, selected.Scope, selected.WindowStart, selected.WindowEnd)
	if err != nil {
		d.Outcome = policyUnavailable
		return d, false, "occupancy_read_failed", err
	}
	d.OccupiedBefore = counts.occupied
	if counts.occupied >= selected.RequestLimit {
		if validSendOnce(auth, authorizationReason) {
			d.Outcome = policyAllowed
			return d, false, "operator_send_once", nil
		}
		d.Outcome = policyHeld
		return d, true, "request_limit_reached", typedPolicy(seam.CodeRequestLimit, "The request limit is reached for this connection and period.", "request_limit_reached")
	}
	if counts.unknown {
		d.Outcome = policyUnavailable
		return d, false, "historical_coverage_unknown", errors.New("historical policy coverage unknown")
	}
	if authorizationReason != "" {
		d.Outcome = policyUnavailable
		return d, false, authorizationReason, errors.New(authorizationReason)
	}
	d.Outcome = policyAllowed
	return d, false, "", nil
}

type usageQueryer interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
	QueryRow(context.Context, string, ...any) *sql.Row
}

func (s *Store) countOccupancy(ctx context.Context, tx usageQueryer, scope seam.RequestLimitScope, start, end time.Time) (occupancy, error) {
	var out occupancy
	query := `SELECT u.projection_json,COALESCE(p.reserved,0) FROM usage_attempts u LEFT JOIN usage_policy_decisions p ON p.attempt_id=u.attempt_id WHERE admitted_ns>=? AND admitted_ns<? AND account_id=? AND route_instance_id=?`
	args := []any{start.UnixNano(), end.UnixNano(), scope.AccountID, scope.RouteInstanceID}
	if scope.ModelBindingID != "" {
		query += ` AND model_binding_id=?`
		args = append(args, scope.ModelBindingID)
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var reserved int
		if err := rows.Scan(&raw, &reserved); err != nil {
			return out, err
		}
		var v seam.UsageAttemptView
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return out, err
		}
		if v.Attribution.Historical {
			attrScope := policyScope(v.Attribution)
			if attrScope.BillingLaneID == "" || attrScope.IntendedClass == "" || sameScope(v.Attribution, scope) {
				out.unknown = true
			}
			continue
		}
		if !sameScope(v.Attribution, scope) {
			continue
		}
		oldUnavailableHold := v.PolicyDecision != nil && v.PolicyDecision.Outcome == policyUnavailable && reserved == 0 && v.Outcome == "held" && v.FinishedAt != nil && !v.NoEffectQualified
		requestHold := v.PolicyDecision != nil && (v.PolicyDecision.Outcome == policyHeld || oldUnavailableHold)
		timeHold := v.TimePolicyDecision != nil && v.TimePolicyDecision.Outcome == timePolicyHeld
		moneyHold := v.MoneyPolicyDecision != nil && v.MoneyPolicyDecision.Outcome == "held"
		if (requestHold || timeHold || moneyHold) && v.EffectAt == nil {
			out.held++
			continue
		}
		if v.EffectAt != nil {
			out.possibleEffect++
		}
		if v.NoEffectQualified && v.EffectAt == nil {
			out.released++
			continue
		}
		if v.EffectAt != nil || v.FinishedAt == nil || !v.NoEffectQualified {
			out.occupied++
		}
		if v.EffectAt == nil && v.FinishedAt == nil {
			out.reserved++
		}
	}
	return out, rows.Err()
}

func insertPolicyDecision(ctx context.Context, tx *ledger.WriteTx, d seam.RequestPolicyDecision, scope seam.RequestLimitScope, held bool) error {
	ruleRaw, err := json.Marshal(d.Rule)
	if err != nil {
		return err
	}
	scopeRaw, err := json.Marshal(scope)
	if err != nil {
		return err
	}
	reserved := 0
	if !held && (d.Outcome == policyAllowed || d.Outcome == policyUnavailable) {
		reserved = 1
	}
	var limit any
	if d.Rule != nil {
		limit = d.Rule.RequestLimit
	}
	_, err = tx.Exec(ctx, `INSERT INTO usage_policy_decisions(decision_id,attempt_id,config_revision,policy_id,outcome,occupied_before,request_limit,rule_json,scope_json,created_ns,reserved,effect_marked,released_at,no_effect_qualified) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(d.DecisionID), string(d.AttemptID), d.ConfigRevision.String(), d.PolicyID, d.Outcome, d.OccupiedBefore, limit, string(ruleRaw), string(scopeRaw), d.CreatedAt.UnixNano(), reserved, 0, nil, 0)
	return err
}

func init() {
	// Version 11 is the policy decision/reservation ledger. Usage migration 7
	// remains the sole source of attempt identity and accounting evidence.
	// The config owner supplies version 10 independently.
	ledger.Register(ledger.Migration{Version: 11, Name: "usage-request-policy", SQL: []string{
		`CREATE TABLE usage_policy_decisions (decision_id TEXT PRIMARY KEY, attempt_id TEXT NOT NULL UNIQUE REFERENCES usage_attempts(attempt_id), config_revision TEXT NOT NULL, policy_id TEXT NOT NULL, outcome TEXT NOT NULL, occupied_before INTEGER NOT NULL, request_limit INTEGER, rule_json TEXT NOT NULL, scope_json TEXT NOT NULL, created_ns INTEGER NOT NULL, reserved INTEGER NOT NULL, effect_marked INTEGER NOT NULL, released_at INTEGER, no_effect_qualified INTEGER NOT NULL)`,
		`CREATE INDEX usage_policy_scope ON usage_policy_decisions(outcome,created_ns)`,
	}})
}
