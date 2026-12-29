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
	"time"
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
		r.NextCursor = ""
		r.Attempts = nil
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
			m.EstimateReferences = nil
			results["spend/"+acct+b] = m
		}
	}
	f, err := os.Create(os.Args[3])
	must(err)
	must(json.NewEncoder(f).Encode(results))
	must(f.Close())
}
