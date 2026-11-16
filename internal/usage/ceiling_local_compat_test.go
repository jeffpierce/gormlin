package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A local server reached at an OpenAI-compatible localhost address that states
// no price runs on the person's own hardware: under a money ceiling it is
// neither priced nor held, a time ceiling on it only warns, and a ceiling
// saved on its lane as metered keeps applying by its own measure. The same
// port pointed at a proxy that lists prices is metered and priced again, and a
// request already recorded keeps the class it was recorded with.
func TestMoneyCeilingDoesNotHoldALocalOpenAICompatibleModel(t *testing.T) {
	now, ctx := time.Now().UTC(), context.Background()
	cfg, route := compatCeilingLane(t, providerconfig.CompatSettings{HostKind: compatdialect.KindCustom, PriceSource: compatdialect.PriceUnpriced})
	var logs bytes.Buffer
	s := &Store{attempts: newBook(), log: slog.New(slog.NewTextHandler(&logs, nil)), requirePolicy: true}
	s.SetPolicyConfigSource(func(context.Context, uint64) (config.Snapshot, error) {
		return config.Snapshot{Config: cfg, Revision: 7}, nil
	})
	asked := 0
	s.SetMoneyPriceQuoter(func(_ context.Context, v seam.UsageAttemptView) (seam.PricingEstimate, string) {
		asked++
		amount := "0.003"
		return seam.PricingEstimate{VendorID: v.Attribution.Metadata.VendorID, VendorModelID: requestModel(v.Attribution), Amount: &amount}, ""
	})
	s.SetMoneyPolicyValuator(func(_ context.Context, views []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
		var out seam.UsageValuationReply
		for _, v := range views {
			out.Attempts = append(out.Attempts, seam.UsageAttemptValuation{AttemptID: v.Attribution.AttemptID, State: seam.UsageValuationUnavailable, Reason: "pricing_estimate_unavailable"})
		}
		return out, nil
	})
	// attempt resolves the request's class as a send does, from the route's settings and last listing.
	attempt := func(id, operation string, listed []seam.ProviderModel) seam.UsageAttribution {
		metadata, decision, err := config.RouteModelRequestMetadata(cfg, route, listed, true)
		if err != nil || decision == nil {
			t.Fatalf("request metadata: %v %+v", err, decision)
		}
		coordinate := &seam.RouteModelCoordinate{RouteModelIntent: route}
		b := coordinate.BindingProjection()
		return seam.UsageAttribution{AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID(operation), AdmittedAt: now,
			ConfigRevision: seam.ConfigRevisionInt(7), RequestedBinding: b, SelectedBinding: b, SelectedRouteModel: coordinate,
			CredentialReferenceID: route.CredentialReference, CredentialGeneration: route.CredentialGeneration, Metadata: metadata}
	}
	get := func(id string) seam.UsageAttemptView {
		st, _ := s.attempts.get(seam.OpaqueID(id))
		return st.view
	}
	window := func() (time.Time, time.Time) { return now.Add(-time.Hour), now.Add(time.Hour) }
	start, end := window()

	unlisted := []seam.ProviderModel{{ID: "qwen3-8b"}}
	local := attempt("a-local", "turn-local", unlisted)
	if local.Metadata.IntendedClass != seam.BillingClassLocal {
		t.Fatalf("a host on this computer that states no price is local: %+v", local.Metadata)
	}
	// Ceilings saved on the lane before this rule name it metered.
	saved := seam.UsagePolicyScope(local)
	saved.IntendedClass = seam.BillingClassMeteredAPI
	cfg.MoneyLimits = []seam.MoneyLimitRule{{PolicyID: "money", Scope: saved, Enabled: true, LimitAmount: "5", Currency: "USD", WindowStart: start, WindowEnd: end}}
	cfg.RequestLimits = []seam.RequestLimitRule{{PolicyID: "count", Scope: saved, Enabled: true, RequestLimit: 1, WindowStart: start, WindowEnd: end}}
	cfg.TimeLimits = []seam.TimeLimitRule{{PolicyID: "time", Scope: saved, Enabled: true, LimitMilliseconds: 0, WindowStart: start, WindowEnd: end}}

	if err := s.BeginAttempt(ctx, local); err != nil {
		t.Fatalf("a local model under money, time and request ceilings is admitted: %v\n%s", err, logs.String())
	}
	v := get("a-local")
	if d := v.MoneyPolicyDecision; d == nil || d.PolicyID != "money" || d.Outcome == "held" || d.Reason != "not_metered_api" || asked != 0 {
		t.Fatalf("a money ceiling neither measures nor prices a local model: %+v asked=%d", d, asked)
	}
	if d := v.TimePolicyDecision; d == nil || d.PolicyID != "time" || d.Outcome != timePolicyAllowed || d.Reason != "elapsed_limit_reached_warn_only" {
		t.Fatalf("a reached time ceiling on a local model only warns: %+v", d)
	}
	if d := v.PolicyDecision; d == nil || d.PolicyID != "count" {
		t.Fatalf("a request-count ceiling saved as metered still applies to the lane: %+v", d)
	}
	// The money ceiling's own measure: the local request is a known zero, not a gap.
	summary, err := s.MoneyPolicySummary(ctx, seam.MoneyPolicyQuery{RequestPolicyQuery: seam.RequestPolicyQuery{Scope: saved, WindowStart: start, WindowEnd: end}, Currency: "USD"})
	if err != nil || !summary.Complete || summary.Amount == nil || *summary.Amount != "0" || len(summary.Gaps) != 0 || summary.ScannedAttempts != 1 {
		t.Fatalf("a local request costs nothing on its lane's money ceiling: %+v err=%v", summary, err)
	}
	var typed seam.TypedError
	if err := s.BeginAttempt(ctx, attempt("a-local-2", "turn-local-2", unlisted)); !errors.As(err, &typed) || get("a-local-2").Outcome != "held" {
		t.Fatalf("the request-count ceiling measures by its own count: the second request is held: %v", err)
	}

	// The same port, now a proxy that lists prices: metered and priced again.
	cfg.RequestLimits, cfg.TimeLimits = nil, nil
	compatCeilingSettings(t, &cfg, providerconfig.CompatSettings{HostKind: compatdialect.KindOpenRouter, PriceSource: compatdialect.PriceListing})
	listed := []seam.ProviderModel{{ID: "qwen3-8b", ListedPrice: &seam.ModelListedPrice{InputPerMillion: "1", OutputPerMillion: "2"}}}
	paid := attempt("a-paid", "turn-paid", listed)
	if paid.Metadata.IntendedClass != seam.BillingClassMeteredAPI {
		t.Fatalf("a localhost host that lists prices stays metered: %+v", paid.Metadata)
	}
	if err := s.BeginAttempt(ctx, paid); err != nil || asked != 1 || get("a-paid").MoneyPolicyDecision.Reason == "not_metered_api" {
		t.Fatalf("a metered request under the same ceiling is priced and measured: %v asked=%d %+v", err, asked, get("a-paid").MoneyPolicyDecision)
	}
	if attempt("a-free-again", "turn-free", unlisted).Metadata.IntendedClass != seam.BillingClassLocal {
		t.Fatal("when the listing states no price again the next request is local again")
	}
	if get("a-local").Attribution.Metadata.IntendedClass != seam.BillingClassLocal {
		t.Fatal("a recorded request keeps the class it was recorded with")
	}
	for _, line := range bytes.Split(logs.Bytes(), []byte("\n")) {
		if bytes.Contains(line, []byte("attempt_id=a-local ")) || bytes.Contains(line, []byte("attempt_id=a-paid ")) || bytes.Contains(line, []byte("local_attempts=")) {
			t.Log(string(line))
		}
	}
}

// compatCeilingLane is one OpenAI-compatible account whose route reaches a
// server on this computer, with its own metered billing lane.
func compatCeilingLane(t *testing.T, settings providerconfig.CompatSettings) (config.Config, seam.RouteModelIntent) {
	modes := []seam.ExecutionMode{seam.ExecutionModeOrdinary}
	desired := providerconfig.Desired{
		Accounts:     []providerconfig.Account{{ID: "lmstudio", VendorID: providerconfig.VendorOpenAICompat, Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "lmstudio-lane", IntendedClass: providerconfig.BillingMeteredAPI}},
		Credentials: []providerconfig.CredentialReference{{ID: "key", AccountID: "lmstudio", Enabled: true,
			Uses: []providerconfig.CredentialUse{{RouteID: "compat", Modes: modes}}}},
		Routes: []providerconfig.Route{{ID: "compat", AccountID: "lmstudio", TypeID: providerconfig.RouteTypeOpenAICompatHTTP, CredentialID: "key",
			BillingLaneID: "lmstudio-lane", Modes: modes, Enabled: true}},
	}
	cfg := config.Config{Providers: &config.ProviderState{Desired: desired, RouteGenerations: map[string]int{"compat": 1}}}
	compatCeilingSettings(t, &cfg, settings)
	return cfg, seam.RouteModelIntent{AccountID: "lmstudio", RouteInstanceID: "compat", RouteTypeID: providerconfig.RouteTypeOpenAICompatHTTP,
		RouteGeneration: 1, CredentialReference: "key", CredentialGeneration: 1, ConfigurationRevision: 7,
		BillingLaneID: "lmstudio-lane", VendorModelID: "qwen3-8b", ExecutionMode: seam.ExecutionModeOrdinary}
}

// compatCeilingSettings saves the route's settings at a localhost base URL.
func compatCeilingSettings(t *testing.T, cfg *config.Config, settings providerconfig.CompatSettings) {
	settings.SchemaVersion, settings.BaseURL, settings.DisplayName = providerconfig.SchemaVersion, "http://127.0.0.1:1234/v1", "LM Studio"
	settings.Dialect = compatdialect.Dialect{}.Normalize()
	if err := settings.Validate(); err != nil {
		t.Fatalf("settings: %v", err)
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers.Desired.Routes[0].Settings = raw
}
