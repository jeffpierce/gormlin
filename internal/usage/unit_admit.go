package usage

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Two canonical unit events describe a provider attempt in this package:
//
//   - usage.admit, written once by beginAttempt when admission ends: the
//     request, elapsed-time and money policy decisions, the hold or the
//     reservation, a duplicate refused, or the cause it failed with.
//   - usage.settle, written once by FinishAttempt when the ledger settles:
//     the effect and dispatch timeline, the evidence retained, the coverage,
//     the cost and the usage-log line.
//
// They are two units, not one, because admission and settlement are two calls
// separated by the whole provider round trip; one event would need a unit held
// open across calls, which diag.Unit does not support (End must be the
// deferred call). Both carry the attempt's operation_id and trace_id, and both
// become children of the caller's unit when ctx carries one.
//
// The lines they replace said "receipt=true"; nothing read that flag
// (internal/diag/handler.go), so the events do not carry it.
const (
	unitKindAdmit  = "usage.admit"
	unitKindSettle = "usage.settle"
)

func (s *Store) startAdmitUnit(ctx context.Context, a seam.UsageAttribution) (context.Context, *diag.Unit) {
	ctx, unit := diag.StartUnit(ctx, s.log, diag.UnitSpec{Kind: unitKindAdmit, Module: seam.ModuleUsage,
		OperationID: a.OperationID, TraceID: a.TraceID})
	unit.Set("attempt_id", a.AttemptID)
	unit.Set("config_revision", a.ConfigRevision)
	unit.Set("dispatch_ordinal", a.DispatchOrdinal)
	unit.Set("vendor_id", a.Metadata.VendorID)
	unit.Set("intended_class", a.Metadata.IntendedClass)
	// The scope is known from the attribution alone, so an admission that
	// ends early (incomplete identity, the recovery fence, a duplicate, a
	// policy error) still names its account, route, model and billing lane.
	scope := policyScope(a)
	unit.Set("account_id", scope.AccountID)
	unit.Set("route_instance_id", scope.RouteInstanceID)
	unit.Set("vendor_model_id", scope.VendorModelID)
	unit.Set("execution_mode", scope.ExecutionMode)
	unit.Set("model_binding_id", scope.ModelBindingID)
	unit.Set("billing_lane_id", scope.BillingLaneID)
	return ctx, unit
}

// recordRequestAdmission puts on the admission pass (unit_admit_eval.go) what
// the request-policy admission line (store.go "usage: request policy
// admission") carried, apart from the scope ids startAdmitUnit already set.
func recordRequestAdmission(unit admitRecorder, a seam.UsageAttribution, decision seam.RequestPolicyDecision,
	countReason, admissionReason string, requestHeld, held, continuing bool, inFlightRule string, policyErr error) {
	unit.Set("request_policy_id", decision.PolicyID)
	unit.Set("request_policy_outcome", decision.Outcome)
	unit.Set("request_decision_reason", countReason)
	unit.Set("request_held", requestHeld)
	unit.Set("admission_held", held)
	unit.Set("admission_reason", admissionReason)
	unit.Set("operation_in_flight", continuing)
	unit.Set("in_flight_rule", inFlightRule)
	unit.Set("request_policy_cause_type", policyCauseType(policyErr))
	unit.Set("request_occupied_before", decision.OccupiedBefore)
	if decision.Rule != nil {
		unit.Set("request_limit", decision.Rule.RequestLimit)
		unit.Set("request_period", decision.Rule.Period)
		unit.Set("request_period_start", decision.Rule.PeriodQuery(a.AdmittedAt).WindowStart)
	}
}

// recordMoneySummary puts the returned money decision's identity on the admit
// event. The per-rule detail stays on the money admission line
// (money_policy_admission.go logMoneyPolicyDecision): a test outside this
// package pins that line's text (cmd/gormlin/pricing_settled_compat_test.go).
func recordMoneySummary(unit admitRecorder, d *seam.MoneyPolicyDecision) {
	if d == nil {
		unit.Set("money_policy_outcome", "not_evaluated")
		return
	}
	unit.Set("money_policy_id", d.PolicyID)
	unit.Set("money_policy_outcome", d.Outcome)
	unit.Set("money_policy_reason", d.Reason)
}

// recordTimePolicyDecision puts on the admission pass what the time-policy
// admission line carried. The rule's scope equals the request's except for
// its saved class, which is kept.
func recordTimePolicyDecision(ctx context.Context, d *seam.TimePolicyDecision, cause error) {
	if d == nil {
		return
	}
	unit := admitRecorderFrom(ctx)
	unit.Set("time_policy_id", d.PolicyID)
	unit.Set("time_policy_outcome", d.Outcome)
	unit.Set("time_policy_reason", d.Reason)
	unit.Set("time_policy_cause_type", policyCauseType(cause))
	if d.Rule != nil {
		unit.Set("time_limit_ms", d.Rule.LimitMilliseconds)
		unit.Set("time_period", d.Rule.Period)
		unit.Set("time_rule_intended_class", d.Rule.Scope.IntendedClass)
	}
	if d.Summary != nil {
		unit.Set("time_elapsed_ms", d.Summary.ElapsedMilliseconds)
		unit.Set("time_complete", d.Summary.Complete)
		unit.Set("time_has_more", d.Summary.HasMore)
		unit.Set("time_period_start", d.Summary.WindowStart)
		unit.Set("time_period_end", d.Summary.WindowEnd)
		unit.Set("time_qualified_intervals", d.Summary.QualifiedIntervals)
		unit.Set("time_gap_count", len(d.Summary.Gaps))
	}
}

// recordMoneyPreflightCause puts on the admission pass what the money preflight
// line carried: a ceiling's money could not be captured or valued, and the
// request goes on to ordinary dispatch.
func recordMoneyPreflightCause(ctx context.Context, reason string, summary *seam.MoneyPolicySummary, err error) {
	unit := admitRecorderFrom(ctx)
	unit.Count("money_preflight_unavailable", 1)
	unit.Set("money_preflight_reason", reason)
	unit.Set("money_preflight_cause_type", policyCauseType(err))
	if summary != nil {
		unit.Set("money_preflight_currency", summary.Currency)
		unit.Set("money_preflight_usage_revision", summary.Revision)
	}
}

// admitted ends the admit unit after the attempt is in the book: the attempt
// id is now held, so a retry with it is refused (existingAttempt). That
// retained claim is the admission's effect; with a preparation it is also in
// the conversation owner's journal.
func admitted(unit *diag.Unit, held bool) {
	unit.SetEffect(seam.EffectCommitted)
	if held {
		unit.SetOutcome(seam.UnitOutcomeHeld)
		return
	}
	unit.SetOutcome(seam.UnitOutcomeCompleted)
}
