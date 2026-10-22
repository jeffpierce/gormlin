package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type policyParkEventQuery interface {
	QueryRow(context.Context, string, ...any) *sql.Row
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) policyParkEventsTx(ctx context.Context, q policyParkEventQuery) ([]seam.AlertEvent, map[string]bool, error) {
	var migration string
	err := q.QueryRow(ctx, `SELECT name FROM ledger_migrations WHERE version=104`).Scan(&migration)
	if err == sql.ErrNoRows {
		return []seam.AlertEvent{}, map[string]bool{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if migration != "conversation-policy-parks" {
		return nil, nil, fmt.Errorf("alerts: migration 104 is %q, not conversation-policy-parks", migration)
	}
	var principal string
	if err = q.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return nil, nil, err
	}
	if principal == "" {
		return nil, nil, fmt.Errorf("alerts: conversation catalog principal is unavailable")
	}
	parkedAttempts := make(map[string]bool)
	historyRows, err := q.Query(ctx, `SELECT park_id,attempt_id FROM conversation_policy_parks`)
	if err != nil {
		return nil, nil, err
	}
	for historyRows.Next() {
		var parkID, attemptID string
		if err = historyRows.Scan(&parkID, &attemptID); err != nil {
			historyRows.Close()
			return nil, nil, err
		}
		if parkID == "" || parkID != attemptID || parkedAttempts[attemptID] {
			historyRows.Close()
			return nil, nil, fmt.Errorf("alerts: retained policy park identity is malformed")
		}
		parkedAttempts[attemptID] = true
	}
	if err = historyRows.Err(); err != nil {
		historyRows.Close()
		return nil, nil, err
	}
	if err = historyRows.Close(); err != nil {
		return nil, nil, err
	}
	rows, err := q.Query(ctx, `SELECT p.park_id,p.principal_id,p.conversation_id,p.operation_id,p.attempt_id,p.state,p.reason,p.created_at,u.projection_json
		FROM conversation_policy_parks p
		JOIN usage_attempts u ON u.attempt_id=p.attempt_id
		JOIN dispatch_intents d ON d.operation_id=p.operation_id AND d.active=1 AND d.state IN ('accepted','started')
		WHERE p.state IN ('parked','ready','resuming','cancel_requested')
		ORDER BY p.created_at DESC,p.park_id DESC`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := make([]seam.AlertEvent, 0)
	for rows.Next() {
		var id, rowPrincipal, conversation, operation, attempt, state, reason, created, projection string
		if err = rows.Scan(&id, &rowPrincipal, &conversation, &operation, &attempt, &state, &reason, &created, &projection); err != nil {
			return nil, nil, err
		}
		if rowPrincipal != principal {
			return nil, nil, fmt.Errorf("alerts: policy park principal does not match the conversation catalog")
		}
		var usage seam.UsageAttemptView
		if err = json.Unmarshal([]byte(projection), &usage); err != nil {
			return nil, nil, fmt.Errorf("alerts: policy park usage projection is malformed: %w", err)
		}
		if err = validatePolicyParkEventSource(ctx, q, id, conversation, operation, attempt, state, reason, created, usage); err != nil {
			return nil, nil, err
		}
		out = append(out, seam.AlertEvent{ID: "policy-park:" + id, EventKind: seam.AlertCeilingReached, Source: "ledger",
			AttemptID: attempt, PolicyParkID: id, OperationID: operation, ConversationID: conversation,
			Reason: reason, ObservedAt: created})
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	return out, parkedAttempts, nil
}

func validatePolicyParkEventSource(ctx context.Context, q policyParkEventQuery, id, conversation, operation, attempt, state, reason, created string, usage seam.UsageAttemptView) error {
	if id == "" || id != attempt || conversation == "" || operation == "" || state == "" ||
		(reason != "request_limit_reached" && reason != "elapsed_time_limit_reached" && reason != "estimated_money_limit_reached") {
		return fmt.Errorf("alerts: policy park source identity is malformed")
	}
	if _, err := time.Parse(time.RFC3339Nano, created); err != nil {
		return fmt.Errorf("alerts: policy park creation time is malformed: %w", err)
	}
	a := usage.Attribution
	if a.Historical || a.AttemptID != seam.OpaqueID(attempt) || a.OperationID != seam.OpaqueID(operation) ||
		a.ConversationID != seam.OpaqueID(conversation) || usage.Outcome != string(seam.OutcomeHeld) ||
		!usage.NoEffectQualified || usage.EffectAt != nil || usage.DispatchedAt != nil || usage.FinishedAt == nil ||
		!usage.FinishedAt.Equal(a.AdmittedAt) || usage.Reason != reason {
		return fmt.Errorf("alerts: policy park does not match its retained held no-effect usage")
	}
	count := usage.PolicyDecision != nil && usage.PolicyDecision.AttemptID == a.AttemptID &&
		usage.PolicyDecision.Outcome == "held" && usage.PolicyDecision.Rule != nil && usage.PolicyDecision.Rule.Enabled &&
		usage.PolicyDecision.PolicyID == usage.PolicyDecision.Rule.PolicyID && usage.PolicyDecision.Rule.RequestLimit >= 0 &&
		usage.PolicyDecision.OccupiedBefore >= usage.PolicyDecision.Rule.RequestLimit && usage.PolicyDecision.CreatedAt.Equal(a.AdmittedAt) &&
		seam.UsageMatchesPolicyScope(a, usage.PolicyDecision.Rule.Scope)
	timed := usage.TimePolicyDecision != nil && usage.TimePolicyDecision.AttemptID == a.AttemptID &&
		usage.TimePolicyDecision.Outcome == "held" && usage.TimePolicyDecision.Rule != nil && usage.TimePolicyDecision.Rule.Enabled &&
		usage.TimePolicyDecision.PolicyID == usage.TimePolicyDecision.Rule.PolicyID && usage.TimePolicyDecision.Rule.LimitMilliseconds >= 0 &&
		usage.TimePolicyDecision.Summary != nil && usage.TimePolicyDecision.DecisionID != "" &&
		usage.TimePolicyDecision.CreatedAt.Equal(a.AdmittedAt) && usage.TimePolicyDecision.Summary.ElapsedMilliseconds >= usage.TimePolicyDecision.Rule.LimitMilliseconds &&
		usage.TimePolicyDecision.Summary.Scope == usage.TimePolicyDecision.Rule.Scope &&
		usage.TimePolicyDecision.Summary.WindowStart.Equal(usage.TimePolicyDecision.Rule.WindowStart) &&
		usage.TimePolicyDecision.Summary.WindowEnd.Equal(usage.TimePolicyDecision.Rule.WindowEnd) &&
		seam.UsageMatchesPolicyScope(a, usage.TimePolicyDecision.Rule.Scope)
	money := qualifiedMoneyAlertDecision(usage)
	if reason == "request_limit_reached" && !count || reason == "elapsed_time_limit_reached" && !timed || reason == "estimated_money_limit_reached" && !money {
		return fmt.Errorf("alerts: policy park has no matching retained held decision")
	}
	if reason == "request_limit_reached" {
		d := usage.PolicyDecision
		var decisionID, revision, policyID, outcome, ruleRaw, scopeRaw string
		var occupied int64
		var limit, released sql.NullInt64
		var reserved, effectMarked int
		err := q.QueryRow(ctx, `SELECT decision_id,config_revision,policy_id,outcome,occupied_before,rule_json,scope_json,request_limit,reserved,effect_marked,released_at
			FROM usage_policy_decisions WHERE attempt_id=?`, attempt).Scan(&decisionID, &revision, &policyID, &outcome, &occupied, &ruleRaw, &scopeRaw, &limit, &reserved, &effectMarked, &released)
		wantRule, marshalErr := json.Marshal(d.Rule)
		wantScope, scopeErr := json.Marshal(seam.UsagePolicyScope(a))
		limitMatches := limit.Valid && d.Rule != nil && limit.Int64 == d.Rule.RequestLimit
		sourceErr := firstPolicyParkError(err, marshalErr, scopeErr)
		if sourceErr != nil || decisionID != string(d.DecisionID) || revision != d.ConfigRevision.String() ||
			policyID != d.PolicyID || outcome != "held" || occupied != d.OccupiedBefore || ruleRaw != string(wantRule) ||
			scopeRaw != string(wantScope) || !limitMatches || reserved != 0 || effectMarked != 0 || released.Valid {
			if sourceErr != nil {
				return fmt.Errorf("alerts: policy park held request decision does not match retained source: %w", sourceErr)
			}
			return fmt.Errorf("alerts: policy park held request decision does not match retained source")
		}
	}
	return nil
}

func qualifiedMoneyAlertDecision(usage seam.UsageAttemptView) bool {
	d := usage.MoneyPolicyDecision
	if d == nil || d.Rule == nil || d.Summary == nil {
		return false
	}
	rule, summary := d.Rule, d.Summary
	if d.AttemptID != usage.Attribution.AttemptID || d.DecisionID == "" || d.Outcome != "held" ||
		d.PolicyID == "" || d.PolicyID != rule.PolicyID || !d.CreatedAt.Equal(usage.Attribution.AdmittedAt) || !rule.Enabled || rule.InactiveReason != "" ||
		!seam.ValidMoneyAmount(rule.LimitAmount) || !seam.ValidMoneyCurrency(rule.Currency) || !rule.WindowEnd.After(rule.WindowStart) ||
		!seam.UsageMatchesPolicyScope(usage.Attribution, rule.Scope) || summary.Scope != rule.Scope || summary.Currency != rule.Currency ||
		!summary.WindowStart.Equal(rule.WindowStart) || !summary.WindowEnd.Equal(rule.WindowEnd) || !seam.ValidMoneyAmount(summary.ValuedSubtotal) {
		return false
	}
	comparison, valid := seam.CompareMoneyAmounts(summary.ValuedSubtotal, rule.LimitAmount)
	return valid && comparison >= 0
}

func firstPolicyParkError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
