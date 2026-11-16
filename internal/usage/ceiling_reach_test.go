package usage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A money ceiling measures in money, so a model priced per token with no price
// cannot be measured: it is held, in the middle of a turn too, its cause names
// the model, and it is warned once per model and lane. A model run on this
// computer has no price and is neither held nor measured. Without a money
// ceiling the same unpriced request is admitted: the rule is about ceilings.
func TestMoneyCeilingHoldsAModelWithNoPrice(t *testing.T) {
	now, ctx := time.Now().UTC(), context.Background()
	cfg, cloud, local := ollamaCeilingLanes(t)
	var logs bytes.Buffer
	s := &Store{attempts: newBook(), log: slog.New(slog.NewTextHandler(&logs, nil)), requirePolicy: true}
	s.SetPolicyConfigSource(func(context.Context, uint64) (config.Snapshot, error) {
		return config.Snapshot{Config: cfg, Revision: 7}, nil
	})
	asked := 0
	s.SetMoneyPriceQuoter(func(_ context.Context, v seam.UsageAttemptView) (seam.PricingEstimate, string) {
		asked++
		if model := requestModel(v.Attribution); model == "newmodel:cloud" {
			return seam.PricingEstimate{VendorID: "ollama", VendorModelID: model, ServiceTier: "standard", SnapshotID: "ollama-prices"}, "pricing_rate_missing:input_applicable_published_rate_unavailable"
		}
		amount := "0.002"
		return seam.PricingEstimate{VendorID: "ollama", VendorModelID: requestModel(v.Attribution), Amount: &amount}, ""
	})
	s.SetMoneyPolicyValuator(func(_ context.Context, views []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
		var out seam.UsageValuationReply
		for _, v := range views {
			out.Attempts = append(out.Attempts, seam.UsageAttemptValuation{AttemptID: v.Attribution.AttemptID, State: seam.UsageValuationUnavailable, Reason: "pricing_estimate_unavailable"})
		}
		return out, nil
	})
	attempt := func(route seam.RouteModelIntent, model, id, operation string) seam.UsageAttribution {
		route.VendorModelID = model
		coordinate := &seam.RouteModelCoordinate{RouteModelIntent: route}
		b := coordinate.BindingProjection()
		class := ""
		for _, lane := range cfg.Providers.Desired.BillingLanes {
			if lane.ID == string(route.BillingLaneID) {
				class = lane.IntendedClass
			}
		}
		return seam.UsageAttribution{AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID(operation), AdmittedAt: now,
			ConfigRevision: seam.ConfigRevisionInt(7), RequestedBinding: b, SelectedBinding: b, SelectedRouteModel: coordinate,
			CredentialReferenceID: route.CredentialReference, CredentialGeneration: route.CredentialGeneration,
			Metadata: seam.UsageBindingMetadata{VendorID: seam.ProviderVendorOllama, BillingLaneID: string(route.BillingLaneID), IntendedClass: class}}
	}
	ceiling := func(a seam.UsageAttribution) seam.MoneyLimitRule {
		return seam.MoneyLimitRule{PolicyID: "m-" + requestModel(a), Scope: seam.UsagePolicyScope(a), Enabled: true, LimitAmount: "5",
			Currency: "USD", WindowStart: now.Add(-time.Hour), WindowEnd: now.Add(time.Hour)}
	}
	moneyOf := func(id string) seam.MoneyPolicyDecision {
		if st, ok := s.attempts.get(seam.OpaqueID(id)); ok && st.view.MoneyPolicyDecision != nil {
			return *st.view.MoneyPolicyDecision
		}
		return seam.MoneyPolicyDecision{}
	}

	unpriced, priced, onThisComputer := attempt(cloud, "newmodel:cloud", "a-new", "turn-new"), attempt(cloud, "gpt-oss:120b", "a-priced", "turn-priced"), attempt(local, "llama3:8b", "a-local", "turn-local")
	cfg.MoneyLimits = []seam.MoneyLimitRule{ceiling(unpriced), ceiling(priced), ceiling(onThisComputer)}
	var typed seam.TypedError
	if err := s.BeginAttempt(ctx, unpriced); !errors.As(err, &typed) || typed.Code != seam.CodeMoneyLimit || !strings.Contains(typed.Message, "newmodel:cloud") || !strings.Contains(typed.Message, "price") {
		t.Fatalf("a model with no price must be held under a money ceiling, naming the model: %v", err)
	}
	if d := moneyOf("a-new"); d.Outcome != "held" || d.Reason != reasonModelPriceUnavailable {
		t.Fatalf("held decision: %+v", d)
	}
	if st, _ := s.attempts.get("a-new"); st.view.Outcome != "held" || st.view.Reason != reasonModelPriceUnavailable {
		t.Fatalf("the held request names its cause: %q %q", st.view.Outcome, st.view.Reason)
	}
	// A running turn is held too: every further request would spend unmeasured.
	finished := now.Add(-time.Minute)
	running := attempt(cloud, "newmodel:cloud", "a-run-1", "turn-run")
	running.AdmittedAt = now.Add(-2 * time.Minute)
	s.attempts.put(attemptState{view: seam.UsageAttemptView{Attribution: running, Outcome: "completed", FinishedAt: &finished, EffectAt: &finished}})
	if err := s.BeginAttempt(ctx, attempt(cloud, "newmodel:cloud", "a-run-2", "turn-run")); !errors.As(err, &typed) || moneyOf("a-run-2").Reason != reasonModelPriceUnavailable {
		t.Fatalf("a running turn's next request to a model with no price must be held: %v", err)
	}
	if n := strings.Count(logs.String(), "money ceiling holds a model with no price"); n != 1 {
		t.Fatalf("a model with no price is warned once per model and lane, warned %d times", n)
	}
	// The request already recorded without a price stays unpriced, never zero.
	summary, err := s.MoneyPolicySummary(ctx, seam.MoneyPolicyQuery{RequestPolicyQuery: seam.RequestPolicyQuery{Scope: ceiling(unpriced).Scope, WindowStart: now.Add(-time.Hour), WindowEnd: now.Add(time.Hour)}, Currency: "USD"})
	if err != nil || summary.Complete || summary.Amount != nil || len(summary.Gaps) != 1 || summary.Gaps[0].AttemptCount != 1 {
		t.Fatalf("a recorded request with no price must stay unpriced: %+v err=%v", summary, err)
	}
	if err := s.BeginAttempt(ctx, priced); err != nil || moneyOf("a-priced").Outcome != "allowed" {
		t.Fatalf("a priced model below its ceiling is admitted: %v %+v", err, moneyOf("a-priced"))
	}
	before := asked
	if err := s.BeginAttempt(ctx, onThisComputer); err != nil || moneyOf("a-local").Reason != "not_metered_api" || asked != before {
		t.Fatalf("a model on this computer is neither priced nor held: %v %+v asked=%d", err, moneyOf("a-local"), asked-before)
	}
	cfg.MoneyLimits = nil
	if err := s.BeginAttempt(ctx, attempt(cloud, "newmodel:cloud", "a-free", "turn-free")); err != nil || asked != before || moneyOf("a-free").Outcome != "not_configured" {
		t.Fatalf("with no money ceiling a model with no price is admitted and not looked up: %v asked=%d", err, asked-before)
	}
}

// ollamaCeilingLanes is one Ollama account with a cloud route (priced per
// token) and a route to this computer, each with its own billing lane.
func ollamaCeilingLanes(t *testing.T) (config.Config, seam.RouteModelIntent, seam.RouteModelIntent) {
	desired := providerconfig.Desired{Accounts: []providerconfig.Account{{ID: "ollama", VendorID: seam.ProviderVendorOllama, Enabled: true}}}
	generations := map[string]int{}
	var routes []seam.RouteModelIntent
	for _, r := range []struct{ id, typeID, lane string }{{"cloud", providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, "cloud-plan"}, {"local", providerconfig.RouteTypeOllamaLocalProxy, "this-computer"}} {
		descriptor, ok := providerconfig.DefaultRegistry().Lookup(r.typeID)
		if !ok || !descriptor.Allows(seam.ExecutionModeOrdinary) {
			t.Fatalf("route type %s is not registered for ordinary use", r.typeID)
		}
		modes := []seam.ExecutionMode{seam.ExecutionModeOrdinary}
		desired.BillingLanes = append(desired.BillingLanes, providerconfig.BillingLane{ID: r.lane, IntendedClass: descriptor.IntendedBillingClass})
		desired.Credentials = append(desired.Credentials, providerconfig.CredentialReference{ID: "key-" + r.id, AccountID: "ollama", Enabled: true,
			Uses: []providerconfig.CredentialUse{{RouteID: r.id, Modes: modes}}})
		desired.Routes = append(desired.Routes, providerconfig.Route{ID: r.id, AccountID: "ollama", TypeID: r.typeID, CredentialID: "key-" + r.id,
			BillingLaneID: r.lane, Modes: modes, Enabled: true})
		generations[r.id] = 1
		routes = append(routes, seam.RouteModelIntent{AccountID: "ollama", RouteInstanceID: seam.OpaqueID(r.id), RouteTypeID: seam.OpaqueID(r.typeID),
			RouteGeneration: 1, CredentialReference: seam.CredentialReferenceID("key-" + r.id), CredentialGeneration: 1, ConfigurationRevision: 7,
			BillingLaneID: seam.OpaqueID(r.lane), ExecutionMode: seam.ExecutionModeOrdinary})
	}
	return config.Config{Providers: &config.ProviderState{Desired: desired, RouteGenerations: generations}}, routes[0], routes[1]
}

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
			estimate := &seam.PricingEstimate{AttemptID: id, EstimateID: "e-" + id, SnapshotID: "ollama-prices", Kind: seam.PricingEstimatedAPI, MeasurementFingerprint: "m-" + string(id), Currency: &usd, Coverage: "complete", Amount: &amount}
			if v.Attribution.SelectedBinding.VendorModelID == "recorded:cloud" {
				// As valuation reads back a usage line's recorded cost: no snapshot.
				estimate.EstimateID, estimate.SnapshotID, estimate.RateSource = "recorded:"+id, "", recordedRateSource
			}
			out.Attempts = append(out.Attempts, seam.UsageAttemptValuation{AttemptID: id, State: seam.UsageValuationEstimated, Kind: seam.PricingEstimatedAPI, MeasurementFingerprint: "m-" + string(id), Estimate: estimate})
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
	// Spend recorded before a restart counts: otherwise every restart resets the ceiling.
	recorded, err := s.MoneyPolicySummary(ctx, lane("recorded:cloud", seam.BillingClassSubscription))
	if err != nil || !recorded.Complete || recorded.Amount == nil || *recorded.Amount != "0.4" {
		t.Fatalf("a request priced from its recorded usage line must count: %+v err=%v", recorded, err)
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
