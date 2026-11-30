package usage

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// startSettleUnit begins the usage.settle unit (unit_admit.go). The attempt's
// identity is read first, without the writer lock, so the event carries the
// operation and trace ids even when the caller's ctx carries no unit.
func (s *Store) startSettleUnit(ctx context.Context, id seam.OpaqueID) (context.Context, *diag.Unit) {
	spec := diag.UnitSpec{Kind: unitKindSettle, Module: seam.ModuleUsage}
	if operation, trace, ok := s.attempts.identity(id); ok {
		spec.OperationID, spec.TraceID = operation, trace
	}
	ctx, unit := diag.StartUnit(ctx, s.log, spec)
	unit.Set("attempt_id", id)
	return ctx, unit
}

// recordRetained puts on the settle event what the book already knows about
// the attempt, before finish can return early: its scope, its effect and
// dispatch timeline, its destination and its evidence. A settlement the
// recovery fence refuses, or one that conflicts with the retained result,
// still says what had happened to the attempt. The settle unit's own effect
// is the usage-log line, which such an end does not write, so the event's
// effect_state stays none; effect_marked says whether the provider request
// itself was reserved.
func recordRetained(unit *diag.Unit, st attemptState) {
	if unit == nil {
		return
	}
	recordAttempt(unit, st)
	recordEffectTimeline(unit, st.view)
}

// recordSettlement puts on the settle event what the per-attempt lines of
// MarkEffect, MarkDispatched, BindNativeTurn, Observe, applyHostEstimate and
// finish carried: one wide event in place of one line per step. The fields
// recordRetained set are overwritten with their settled values.
func recordSettlement(unit *diag.Unit, st attemptState, providerFinal bool) {
	if unit == nil {
		return
	}
	recordAttempt(unit, st)
	recordFinishStage(unit, st.view)
	unit.Set("provider_final_counts", providerFinal)
}

// recordAttempt sets fields only, so it can run before and after settling.
func recordAttempt(unit *diag.Unit, st attemptState) {
	v, a := st.view, st.view.Attribution
	unit.Set("attempt_outcome", v.Outcome)
	unit.Set("stop_reason", v.StopReason)
	unit.Set("coverage", v.Coverage)
	unit.Set("coverage_reason", v.Reason)
	unit.Set("no_effect_qualified", v.NoEffectQualified)
	unit.Set("conversation_id", a.ConversationID)
	unit.Set("config_revision", a.ConfigRevision)
	unit.Set("dispatch_ordinal", a.DispatchOrdinal)
	unit.Set("account_id", a.SelectedBinding.AccountID)
	unit.Set("route_instance_id", a.SelectedBinding.RouteInstanceID)
	unit.Set("vendor_model_id", a.SelectedBinding.VendorModelID)
	unit.Set("billing_lane_id", a.Metadata.BillingLaneID)
	unit.Set("observed_destination", v.ObservedDestination)
	unit.Set("native_baseline_known", st.baseline != nil)
	unit.Set("effect_marked", v.EffectAt != nil)
	unit.Set("dispatch_marked", v.DispatchedAt != nil)
	if v.ProviderSession != nil {
		unit.Set("provider_session_id", v.ProviderSession.ProviderSessionID)
		unit.Set("provider_turn_id", v.ProviderSession.ProviderTurnID)
	}
	unit.Set("evidence_count", v.EvidenceCount)
	unit.Set("latest_evidence_id", v.LatestEvidenceID)
	unit.Set("last_source", v.LastSource)
	unit.Set("usage_evidence_class", v.UsageEvidenceClass)
	if o := v.LastObservation; o != nil {
		unit.Set("last_scope", o.Scope)
		unit.Set("service_tier", o.ObservedServiceTier)
	}
	recordCounters(unit, v.Counters)
	if e := v.HostEstimate; e != nil {
		unit.Set("host_estimate_reason", e.Reason)
		unit.Set("host_estimate_input_basis", e.InputBasis)
		unit.Set("host_estimate_output_basis", e.OutputBasis)
	}
	request, elapsed, money := "not_evaluated", "not_evaluated", "not_evaluated"
	if v.PolicyDecision != nil {
		request = v.PolicyDecision.Outcome
	}
	if v.TimePolicyDecision != nil {
		elapsed = v.TimePolicyDecision.Outcome
	}
	if v.MoneyPolicyDecision != nil {
		money = v.MoneyPolicyDecision.Outcome
	}
	unit.Set("request_policy_outcome", request)
	unit.Set("time_policy_outcome", elapsed)
	unit.Set("money_policy_outcome", money)
}

// recordEffectTimeline turns the attempt's own timestamps into stages: how
// long it waited from admission to its effect and from effect to dispatch.
// recordFinishStage adds the time from dispatch (or the effect, when dispatch
// was never marked) to its end. Stages accumulate, so each runs once per
// event. A missing or backwards pair records no stage.
func recordEffectTimeline(unit *diag.Unit, v seam.UsageAttemptView) {
	admitted := v.Attribution.AdmittedAt
	addSpan(unit, "admitted_to_effect", &admitted, v.EffectAt)
	addSpan(unit, "effect_to_dispatch", v.EffectAt, v.DispatchedAt)
}

func recordFinishStage(unit *diag.Unit, v seam.UsageAttemptView) {
	if v.DispatchedAt != nil {
		addSpan(unit, "dispatch_to_finish", v.DispatchedAt, v.FinishedAt)
	} else {
		addSpan(unit, "effect_to_finish", v.EffectAt, v.FinishedAt)
	}
}

func addSpan(unit *diag.Unit, name string, from, to *time.Time) {
	if from == nil || to == nil || to.Before(*from) {
		return
	}
	unit.AddStage(name, to.Sub(*from))
}

func recordCounters(unit *diag.Unit, c seam.UsageCounters) {
	for _, f := range []struct {
		key string
		n   *int64
	}{{"input_tokens", c.InputTokens}, {"output_tokens", c.OutputTokens}, {"total_tokens", c.TotalTokens}} {
		if f.n != nil {
			unit.Set(f.key, *f.n)
		}
	}
}
