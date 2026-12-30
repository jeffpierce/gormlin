package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/pricing"
	pc "github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
	"github.com/jeffpierce/gormlin/internal/usagevaluation"
	"io"
	"log/slog"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	slog.SetDefault(log)
	if len(os.Args) > 2 && (os.Args[2] == "live" || os.Args[2] == "restart") {
		midnight(ctx, log)
		return
	}
	h, err := homes.Open(os.Args[1], log)
	must(err)
	var first, last runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&first)
	before := bytesRead()
	t := time.Now()
	s := usage.NewStore(h, log)
	elapsed := time.Since(t)
	read := bytesRead() - before
	runtime.GC()
	runtime.ReadMemStats(&last)
	runtime.KeepAlive(s)
	fmt.Printf("BOOK %s %s %v %d bytes read heap delta %d\n", os.Args[0], os.Args[1], elapsed, read, int64(last.HeapAlloc)-int64(first.HeapAlloc))
	if len(os.Args) == 2 {
		return
	}
	val := usagevaluation.New(s, pricing.NewStore(log, nil, nil), "")
	s.SetMoneyPolicyValuator(val.ValueCapturedAttempts)
	end, err := time.Parse(time.DateOnly, os.Args[2])
	must(err)
	today := end.AddDate(0, 0, -1)
	start := time.Date(today.Year(), today.Month()-1, 1, 0, 0, 0, 0, time.UTC)
	results := map[string]any{}
	must(s.ApplySessionBudget(seam.SessionBudgetUpdate{ConfigRevision: 1, BudgetTokens: 4000000, ObservedAt: end}))
	for _, days := range []int{30, 90} {
		r, err := s.UsageHistory(ctx, seam.UsageHistoryRequest{Days: days})
		must(err)
		r.AsOf = time.Time{}
		results[fmt.Sprint("history", days)] = r
	}
	results["budgetCrossings"] = s.SessionBudgetCrossings(ctx)
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		capture, err := s.CaptureSummary(ctx, seam.UsageSummaryRequest{CalendarDate: date, CalendarTimezone: "UTC", Limit: 1})
		must(err)
		r := capture.Summary
		r.AsOf = time.Time{}
		r.Live.AsOf = time.Time{}

		w, reason := bridge.ProofValue(ctx, val, capture.Attempts)
		if w == nil {
			panic(reason)
		}
		w.ObservedAt = time.Time{}
		r.WindowValuation = w
		results[date] = r
	}
	for a := 0; a < 4; a++ {
		acct := fmt.Sprint("a", a)
		class := "metered-api"
		if a == 3 {
			class = "subscription"
		}
		for model := 0; model < 5; model++ {
			b := fmt.Sprint("b", model)
			scope := seam.RequestLimitScope{AccountID: acct, RouteInstanceID: fmt.Sprint("r", a), ModelBindingID: b, BillingLaneID: fmt.Sprint("lane-", a), IntendedClass: class}
			q := seam.RequestPolicyQuery{Scope: scope, WindowStart: start, WindowEnd: end}
			p, err := s.PolicySummary(ctx, q)
			must(err)
			p.AsOf = time.Time{}
			results["requests/"+acct+b] = p
			t, err := s.TimePolicySummary(ctx, q)
			must(err)
			t.AsOf = time.Time{}
			results["time/"+acct+b] = t
			m, err := s.MoneyPolicySummary(ctx, seam.MoneyPolicyQuery{RequestPolicyQuery: q, Currency: "USD"})
			must(err)
			m.AsOf = time.Time{}

			results["spend/"+acct+b] = m
		}
	}
	measure(ctx, s, val, end.AddDate(0, 0, -1), results)
	f, err := os.Create(os.Args[3])
	must(err)
	must(json.NewEncoder(f).Encode(results))
	must(f.Close())
}

var ioCounters = syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessIoCounters")

func bytesRead() uint64 {
	var counters [6]uint64
	ok, _, err := ioCounters.Call(^uintptr(0), uintptr(unsafe.Pointer(&counters[0])))
	if ok == 0 {
		panic(err)
	}
	return counters[3]
}
func measure(ctx context.Context, s *usage.Store, val *usagevaluation.Evaluator, day time.Time, results map[string]any) {
	q := seam.UsageSummaryRequest{CalendarDate: "today", CalendarTimezone: "local", Limit: 25}
	billing := day.AddDate(0, 0, -12).Day()
	account := seam.ProviderTopologyAccount{ID: "a0", VendorID: "openai", PlanCreditPlan: seam.PlanCreditPro, PlanCreditBillingDay: &billing}
	var summary, plan time.Duration
	var reads, planReads uint64
	for i := range 60 {
		at := day.Add(time.Duration(i+2) * time.Second)
		id := seam.OpaqueID(fmt.Sprintf("closing-%03d", i))
		b := seam.BindingCoordinate{AccountID: "a0", RouteInstanceID: "r0", RouteTypeID: "openai", RouteGeneration: 1, ModelBindingID: "b0", VendorModelID: "model-0", ExecutionMode: "ordinary"}
		must(s.BeginAttempt(ctx, seam.UsageAttribution{AttemptID: id, ConversationID: "conversation-0", OperationID: "op-" + id, SelectedBinding: b, Metadata: seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "lane-0", IntendedClass: "metered-api", AccountLabel: "account 0"}, AdmittedAt: at}))
		must(s.MarkEffect(ctx, id, seam.UsageEffect{ObservedAt: at}))
		must(s.MarkDispatched(ctx, id, at))
		in, out := int64(130+i), int64(17)
		o := seam.UsageObservation{Scope: "request_cumulative", Source: "openai.responses.usage", ObservedAt: at, ProviderRequestID: "provider-" + string(id), ObservedServiceTier: "standard", EvidenceClass: "reported", Counters: seam.UsageCounters{InputTokens: &in, OutputTokens: &out}, Complete: true}
		must(s.Observe(ctx, id, o))
		o.ProviderRequestID = ""
		must(s.Observe(ctx, id, o))
		must(s.FinishAttempt(ctx, id, seam.UsageAttemptResult{FinishedAt: at.Add(time.Millisecond), Outcome: "completed"}))
		before := bytesRead()
		t := time.Now()
		capture, err := s.CaptureSummary(ctx, q)
		summary += time.Since(t)
		reads += bytesRead() - before
		must(err)
		r := capture.Summary
		r.AsOf = time.Time{}
		r.Live.AsOf = time.Time{}
		for j := range r.Attempts {
			v := &r.Attempts[j]
			v.FirstEvidenceID = ""
			v.LatestEvidenceID = ""
			v.LastObservationID = ""
			v.ReceiptID = ""
		}
		results[fmt.Sprint("read/", i)] = r
		before = bytesRead()
		t = time.Now()
		projection := bridge.ProofPlan(ctx, s, val, account, day.Add(5*time.Minute))
		plan += time.Since(t)
		planReads += bytesRead() - before
		if i == 0 {
			fmt.Println("PLAN first", os.Args[1], plan, planReads)
		}
		results[fmt.Sprint("plan/", i)] = projection
	}
	fmt.Printf("METRIC %s 60 summaries %v %d read bytes; 60 credit projections %v %d read bytes\n", os.Args[1], summary, reads, plan, planReads)
	results["budgetAfter"] = s.SessionBudgetCrossings(ctx)
	history, err := s.UsageHistory(ctx, seam.UsageHistoryRequest{Days: 30})
	must(err)
	history.AsOf = time.Time{}
	results["historyAfter"] = history
	olderChat(ctx, s, results)
	admissions(ctx, s, day, results)
}
func admissions(ctx context.Context, s *usage.Store, day time.Time, results map[string]any) {
	desc, ok := pc.DefaultRegistry().Lookup(pc.RouteTypeOpenAIAPIHTTP)
	if !ok {
		panic("descriptor")
	}
	modes := []seam.ExecutionMode{"ordinary"}
	intent := seam.RouteModelIntent{AccountID: "a1", RouteInstanceID: "r1", RouteTypeID: pc.RouteTypeOpenAIAPIHTTP, RouteGeneration: 1, CredentialReference: "fake", CredentialGeneration: 1, ConfigurationRevision: 1, BillingLaneID: "lane-1", VendorModelID: "model-1", ExecutionMode: "ordinary", ObservationID: "obs"}
	route := &seam.RouteModelCoordinate{RouteModelIntent: intent, ObservationAt: day}
	binding := route.BindingProjection()
	cfg := config.Config{Providers: &config.ProviderState{RouteGenerations: map[string]int{"r1": 1}, Desired: pc.Desired{Accounts: []pc.Account{{ID: "a1", VendorID: desc.VendorID, Enabled: true}}, Routes: []pc.Route{{ID: "r1", AccountID: "a1", TypeID: pc.RouteTypeOpenAIAPIHTTP, Enabled: true, CredentialID: "fake", BillingLaneID: "lane-1", Modes: modes}}, Credentials: []pc.CredentialReference{{ID: "fake", AccountID: "a1", Enabled: true, Uses: []pc.CredentialUse{{RouteID: "r1", Modes: modes}}}}, BillingLanes: []pc.BillingLane{{ID: "lane-1", IntendedClass: desc.IntendedBillingClass}}}}}
	meta, err := config.RouteModelMetadata(cfg, intent)
	must(err)
	a := seam.UsageAttribution{SelectedRouteModel: route, RequestedBinding: binding, SelectedBinding: binding, Metadata: meta, CredentialReferenceID: "fake", CredentialGeneration: 1, ConfigRevision: seam.ConfigRevisionInt(1), ConversationID: "probe"}
	cfg.MoneyLimits = []seam.MoneyLimitRule{{Scope: seam.UsagePolicyScope(a), PolicyID: "proof", Enabled: true, Currency: "USD", LimitAmount: "999999", Period: seam.CeilingPeriodMonth, WindowStart: day.AddDate(0, 0, -12), WindowEnd: day.AddDate(0, 2, 1)}}
	s.SetPolicyConfigSource(func(context.Context, uint64) (config.Snapshot, error) {
		return config.Snapshot{Config: cfg, Revision: 1}, nil
	})
	s.RequirePolicy()
	var elapsed time.Duration
	var read uint64
	for i := range 20 {
		a.AdmittedAt = day.Add(time.Duration(i+90) * time.Second)
		a.AttemptID = seam.OpaqueID(fmt.Sprintf("probe-%02d", i))
		a.OperationID = "op-" + a.AttemptID
		before := bytesRead()
		t := time.Now()
		err := s.BeginAttempt(ctx, a)
		elapsed += time.Since(t)
		delta := bytesRead() - before
		read += delta
		fmt.Println("ADMISSION", i, delta)
		must(err)
		views, err := s.AttemptsByID(ctx, []seam.OpaqueID{a.AttemptID})
		must(err)
		decision := views[0].MoneyPolicyDecision
		if decision == nil || decision.Summary == nil {
			panic(fmt.Sprintf("no measure %+v", decision))
		}
		decision.DecisionID = ""
		decision.Summary.AsOf = time.Time{}
		results[fmt.Sprint("ceiling/", i)] = decision
		if i == 0 {
			fmt.Println("CEILING first", os.Args[1], elapsed, read, decision.Summary.ScannedAttempts, decision.Summary.ValuedSubtotal, decision.Reason)
		}
	}
	fmt.Println("CEILING 20", os.Args[1], elapsed, read)
}

func olderChat(ctx context.Context, s *usage.Store, results map[string]any) {
	b := seam.BindingCoordinate{AccountID: "a1", RouteInstanceID: "r1", RouteTypeID: "openai", RouteGeneration: 1, ModelBindingID: "b1", VendorModelID: "model-1", ExecutionMode: "ordinary"}
	target := contextwindow.Target{ConversationID: "yesterday", Binding: &b}
	before := bytesRead()
	t := time.Now()
	for i := range 60 {
		results[fmt.Sprint("context/", i)] = contextwindow.Measure(ctx, s, nil, target)
	}
	fmt.Println("CONTEXT 60", time.Since(t), bytesRead()-before, results["context/0"].(seam.ContextWindowMeasurement).Status)
	var ids []seam.OpaqueID
	for i := range 512 {
		ids = append(ids, seam.OpaqueID(fmt.Sprintf("busy-operation-%05d", i)))
	}
	before = bytesRead()
	t = time.Now()
	routes, err := s.ReadTurnRoutes(ctx, "yesterday", ids)
	must(err)
	fmt.Println("ROUTES", len(routes), time.Since(t), bytesRead()-before)
	results["routes"] = routes
}

func midnight(ctx context.Context, log *slog.Logger) {
	// The actual wall clock crosses midnight in a private fixed-offset zone.
	// Neither the host clock nor a single product source line is changed.
	now := time.Now().UTC().Truncate(time.Second)
	cut := now.Add(6 * time.Second)
	time.Local = time.FixedZone("readout", -int(cut.Unix()%86400))
	h, err := homes.Open(os.Args[1], log)
	must(err)
	s := usage.NewStore(h, log)
	p := pricing.NewStore(log, nil, nil)
	val := usagevaluation.New(s, p, "")
	s.SetMoneyPolicyValuator(val.ValueCapturedAttempts)
	id := seam.OpaqueID("partly-priced")
	results := map[string]any{}
	read := func(key string) {
		before := bytesRead()
		views, err := s.AttemptsByID(ctx, []seam.OpaqueID{id})
		must(err)
		n := bytesRead() - before
		w, why := bridge.ProofValue(ctx, val, views)
		if w == nil {
			panic(why)
		}
		w.ObservedAt = time.Time{}
		results[key] = w
		fmt.Println("MIDNIGHT", key, time.Now().Format("2006-01-02 15:04:05"), n, "read", len(views), w.Models)
	}
	if os.Args[2] == "live" {
		p.PublishCompatRates("partial", seam.CompatRateSourceOperator, []seam.CompatModelRate{{Model: "example", InputPerMillion: "2", OutputPerMillion: "5"}})
		b := seam.BindingCoordinate{AccountID: "partial", RouteInstanceID: "test-route", RouteTypeID: "openai", RouteGeneration: 1, ModelBindingID: "example", VendorModelID: "example", ExecutionMode: "ordinary"}
		a := seam.UsageAttribution{AttemptID: id, ConversationID: "midnight", OperationID: "op-partial", SelectedBinding: b, RequestedBinding: b, Metadata: seam.UsageBindingMetadata{VendorID: seam.ProviderVendorOpenAICompat, BillingLaneID: "lane-p", IntendedClass: "metered-api"}, AdmittedAt: now}
		must(s.BeginAttempt(ctx, a))
		must(s.MarkEffect(ctx, id, seam.UsageEffect{ObservedAt: now}))
		must(s.MarkDispatched(ctx, id, now))
		in, out, cache, total := int64(1000), int64(20), int64(300), int64(1020)
		o := seam.UsageObservation{Scope: "request_cumulative", Source: "openai.responses.usage", ObservedAt: now, ObservedServiceTier: "standard", EvidenceClass: "reported", Counters: seam.UsageCounters{InputTokens: &in, OutputTokens: &out, CacheReadTokens: &cache, TotalTokens: &total}, Complete: true}
		must(s.Observe(ctx, id, o))
		must(s.FinishAttempt(ctx, id, seam.UsageAttemptResult{Outcome: "completed", FinishedAt: now.Add(time.Millisecond)}))
		read("live")
		<-time.After(time.Until(cut.Add(50 * time.Millisecond)))
		read("midnight")
	} else {
		read("restart")
	}
	f, err := os.Create(os.Args[3])
	must(err)
	must(json.NewEncoder(f).Encode(results))
	must(f.Close())
}
