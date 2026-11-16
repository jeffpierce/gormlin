package usage

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A money ceiling measures and stops every lane priced per token. Ollama's
// cloud is one (its plan is a dollar allowance drawn down at its published
// per-token prices) although its routes are in the subscription class; if it
// were left out, its money ceiling would never stop anything. A model on this
// computer is never priced, and a model whose price is unknown is reported as
// unpriced, not counted as free.
func TestMoneyCeilingMeasuresOllamaCloudPerToken(t *testing.T) {
	routes, err := catalog.RouteTypes()
	if err != nil {
		t.Fatal(err)
	}
	priced := map[string]bool{}
	for _, route := range routes {
		got := seam.PricedPerToken(route.VendorID, route.IntendedBillingLane)
		priced[route.RouteTypeID] = got
		if route.IntendedBillingLane == seam.BillingClassMeteredAPI && !got {
			t.Errorf("metered route %s must be priced per token", route.RouteTypeID)
		}
	}
	for id, want := range map[string]bool{"RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP": true, "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY": true,
		"RT-OLLAMA-LOCAL-PROXY": false, "RT-ANTHROPIC-SUBSCRIPTION-MESSAGES": false, "RT-OPENAI-SUBSCRIPTION-APPSERVER": false} {
		if priced[id] != want {
			t.Errorf("route %s priced per token = %v, want %v", id, priced[id], want)
		}
	}

	now := time.Now().UTC()
	usd, amount := "USD", "0.40"
	s := &Store{attempts: newBook(), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.SetMoneyPolicyValuator(func(_ context.Context, views []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
		var out seam.UsageValuationReply
		for _, v := range views {
			id := v.Attribution.AttemptID
			if v.Attribution.SelectedBinding.VendorModelID == "unpriced:cloud" {
				out.Attempts = append(out.Attempts, seam.UsageAttemptValuation{AttemptID: id, State: seam.UsageValuationUnavailable, Reason: "pricing_estimate_unavailable"})
				continue
			}
			out.Attempts = append(out.Attempts, seam.UsageAttemptValuation{AttemptID: id, State: seam.UsageValuationEstimated, Kind: seam.PricingEstimatedAPI, MeasurementFingerprint: "m-" + string(id),
				Estimate: &seam.PricingEstimate{AttemptID: id, EstimateID: "e-" + id, SnapshotID: "ollama-prices", Kind: seam.PricingEstimatedAPI, MeasurementFingerprint: "m-" + string(id), Currency: &usd, Coverage: "complete", Amount: &amount}})
		}
		return out, nil
	})
	lane := func(model, class string) seam.MoneyPolicyQuery {
		scope := seam.RequestLimitScope{AccountID: "ollama-acct", RouteInstanceID: "ollama-cloud", VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "ollama-plan", IntendedClass: class}
		finished := now.Add(-9 * time.Minute)
		s.attempts.put(attemptState{view: seam.UsageAttemptView{Outcome: "completed", FinishedAt: &finished, Attribution: seam.UsageAttribution{
			AttemptID: seam.OpaqueID("a-" + model + class), OperationID: "turn", AdmittedAt: now.Add(-10 * time.Minute),
			SelectedBinding: seam.BindingCoordinate{AccountID: "ollama-acct", RouteInstanceID: "ollama-cloud", VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary},
			Metadata:        seam.UsageBindingMetadata{VendorID: seam.ProviderVendorOllama, BillingLaneID: "ollama-plan", IntendedClass: class}}}})
		return seam.MoneyPolicyQuery{RequestPolicyQuery: seam.RequestPolicyQuery{Scope: scope, WindowStart: now.Add(-time.Hour), WindowEnd: now.Add(time.Hour)}, Currency: "USD"}
	}
	ctx := context.Background()

	cloud, err := s.MoneyPolicySummary(ctx, lane("gpt-oss:120b-cloud", seam.BillingClassSubscription))
	if err != nil || !cloud.Complete || cloud.Amount == nil || *cloud.Amount != "0.4" {
		t.Fatalf("an Ollama cloud request must count at its published price: %+v err=%v", cloud, err)
	}
	unpriced, err := s.MoneyPolicySummary(ctx, lane("unpriced:cloud", seam.BillingClassSubscription))
	if err != nil || unpriced.Complete || unpriced.Amount != nil || len(unpriced.Gaps) != 1 || unpriced.Gaps[0].AttemptCount != 1 {
		t.Fatalf("a model with no published price must be reported unpriced, not free: %+v err=%v", unpriced, err)
	}
	local, err := s.MoneyPolicySummary(ctx, lane("llama3:8b", seam.BillingClassLocal))
	if err != nil || len(local.Gaps) != 1 || local.Gaps[0].Reason != "not_metered_api" {
		t.Fatalf("a model run on this computer has no spend to measure: %+v err=%v", local, err)
	}
}

// Reaching a ceiling stops new work on billed lanes. Three mistakes here cost
// money: a cloud lane (Ollama's cloud is billed per token) treated as local,
// so its elapsed-time ceiling never stops it; a running turn treated as new
// work and stopped half-done at a request or time ceiling; or a running turn
// let past a money ceiling, spending more with every follow-up.
func TestCeilingReachWarnsOnlyLocallyAndLetsRunningWorkFinish(t *testing.T) {
	routes, err := catalog.RouteTypes()
	if err != nil {
		t.Fatal(err)
	}
	warned := map[string]bool{}
	for _, route := range routes {
		if seam.TimeLimitWarnsOnly(seam.RequestLimitScope{IntendedClass: route.IntendedBillingLane}) {
			warned[route.RouteTypeID] = true
		}
	}
	if len(warned) != 1 || !warned["RT-OLLAMA-LOCAL-PROXY"] {
		t.Fatalf("only the local Ollama route may warn instead of stopping; warn-only routes: %v", warned)
	}

	b := newBook()
	put := func(attempt, operation seam.OpaqueID, outcome string) {
		b.put(attemptState{view: seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: attempt, OperationID: operation}, Outcome: outcome}})
	}
	put("a1", "turn", "held")
	if b.operationAdmitted("turn") {
		t.Fatal("a turn whose only request was held has not started, so a ceiling must still stop it")
	}
	put("a2", "turn", "completed")
	if !b.operationAdmitted("turn") {
		t.Fatal("a turn with an admitted request is running; its follow-ups must finish")
	}
	if b.operationAdmitted("other-turn") || b.operationAdmitted("") {
		t.Fatal("another or unnamed operation is not running")
	}

	for _, m := range []ceilingMeasure{measureRequests, measureElapsed, measureMoney} {
		if reachedCeilingAdmits(m, false) {
			t.Fatalf("measure %d: a reached ceiling must stop new work", m)
		}
	}
	if !reachedCeilingAdmits(measureRequests, true) || !reachedCeilingAdmits(measureElapsed, true) {
		t.Fatal("a running turn finishes at a reached request or elapsed-time ceiling")
	}
	if reachedCeilingAdmits(measureMoney, true) {
		t.Fatal("a reached money ceiling must hold a running turn's next request")
	}
	if got := admissionCeilingRule(true, false, false, true, reasonInFlight, "", "estimated_lower_bound_reached"); got != ruleMoneyStopsRunning {
		t.Fatalf("a running turn held by money is logged as %q", got)
	}
	if got := admissionCeilingRule(true, false, false, false, reasonInFlight, "", ""); got != ruleRunningWorkFinishes {
		t.Fatalf("a running turn let through a request ceiling is logged as %q", got)
	}
	if got := admissionCeilingRule(false, true, false, false, "request_limit_reached", "", ""); got != ruleNewWorkStops {
		t.Fatalf("a new turn held at a request ceiling is logged as %q", got)
	}
}
