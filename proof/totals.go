package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/pricing"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
	"github.com/jeffpierce/gormlin/internal/usagevaluation"
	"io"
	"log/slog"
	"os"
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
	h, err := homes.Open(os.Args[1], log)
	must(err)
	s := usage.NewStore(h, log)
	val := usagevaluation.New(s, pricing.NewStore(log, nil, nil), "")
	s.SetMoneyPolicyValuator(val.ValueCapturedAttempts)
	end, err := time.Parse(time.DateOnly, os.Args[2])
	must(err)
	start := end.AddDate(0, 0, -150)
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
		results[fmt.Sprint("plan/", i)] = projection
	}
	fmt.Printf("METRIC %s 60 summaries %v %d read bytes; 60 credit projections %v %d read bytes\n", os.Args[1], summary, reads, plan, planReads)
	results["budgetAfter"] = s.SessionBudgetCrossings(ctx)
	history, err := s.UsageHistory(ctx, seam.UsageHistoryRequest{Days: 30})
	must(err)
	history.AsOf = time.Time{}
	results["historyAfter"] = history
}
