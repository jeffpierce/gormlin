package usage

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A recurring ceiling counts only the period a moment falls in. Getting the
// period wrong stops work a person paid for, or lets yesterday's spending hide
// today's; a ceiling saved before periods existed must count exactly as before.
func TestCeilingPeriodDecidesWhatIsCounted(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	start, end := at("2026-01-31T06:00:00Z"), at("2026-06-01T00:00:00Z")
	for _, c := range []struct{ period, now, from, to string }{
		{"day", "2026-02-02T05:59:59Z", "2026-02-01T06:00:00Z", "2026-02-02T06:00:00Z"},
		{"day", "2026-02-02T06:00:00Z", "2026-02-02T06:00:00Z", "2026-02-03T06:00:00Z"},
		{"week", "2026-02-07T06:00:00Z", "2026-02-07T06:00:00Z", "2026-02-14T06:00:00Z"},
		{"month", "2026-02-28T05:00:00Z", "2026-01-31T06:00:00Z", "2026-02-28T06:00:00Z"},
		{"month", "2026-02-28T06:00:00Z", "2026-02-28T06:00:00Z", "2026-03-31T06:00:00Z"},
		{"month", "2026-05-31T07:00:00Z", "2026-05-31T06:00:00Z", "2026-06-01T00:00:00Z"},
		{"day", "2025-12-01T00:00:00Z", "2026-01-31T06:00:00Z", "2026-02-01T06:00:00Z"},
		{"", "2026-03-10T00:00:00Z", "2026-01-31T06:00:00Z", "2026-06-01T00:00:00Z"},
	} {
		from, to := seam.CeilingPeriodAt(c.period, start, end, at(c.now))
		if !from.Equal(at(c.from)) || !to.Equal(at(c.to)) {
			t.Errorf("period %q at %s: got [%s, %s), want [%s, %s)", c.period, c.now, from, to, c.from, c.to)
		}
	}

	scope := seam.RequestLimitScope{AccountID: "acct", RouteInstanceID: "route", VendorModelID: "model",
		ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "lane", IntendedClass: "subscription"}
	s := &Store{attempts: newBook()}
	admit := func(id string, when time.Time) {
		s.attempts.put(attemptState{view: seam.UsageAttemptView{Outcome: "admitted", Attribution: seam.UsageAttribution{
			AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID("op-" + id), AdmittedAt: when,
			SelectedBinding: seam.BindingCoordinate{AccountID: "acct", RouteInstanceID: "route", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary},
			Metadata:        seam.UsageBindingMetadata{BillingLaneID: "lane", IntendedClass: "subscription"}}}})
	}
	admit("before-window", at("2026-01-30T12:00:00Z"))
	admit("yesterday", at("2026-02-01T23:00:00Z"))
	admit("today", at("2026-02-02T07:00:00Z"))
	now := at("2026-02-02T08:00:00Z")

	daily := seam.RequestLimitRule{PolicyID: "p", Scope: scope, Enabled: true, RequestLimit: 2, WindowStart: start, WindowEnd: end, Period: seam.CeilingPeriodDay}
	q := daily.PeriodQuery(now)
	if got := s.countOccupancy(q.Scope, q.WindowStart, q.WindowEnd).occupied; got != 1 {
		t.Fatalf("a daily ceiling counted %d requests; usage before today's period start must not count", got)
	}

	once := daily
	once.Period = ""
	q = once.PeriodQuery(now)
	if !q.WindowStart.Equal(start) || !q.WindowEnd.Equal(end) {
		t.Fatalf("a ceiling saved without a period must measure its whole window, got [%s, %s)", q.WindowStart, q.WindowEnd)
	}
	if got := s.countOccupancy(q.Scope, q.WindowStart, q.WindowEnd).occupied; got != 2 {
		t.Fatalf("a ceiling without a period counted %d requests, want the 2 inside its window", got)
	}

	asked := seam.RequestPolicyQuery{Scope: scope, WindowStart: start, WindowEnd: end, Period: seam.CeilingPeriodWeek}.InPeriod(now)
	if asked.Period != seam.CeilingPeriodWeek || !asked.WindowStart.Equal(at("2026-01-31T06:00:00Z")) || !asked.WindowEnd.Equal(at("2026-02-07T06:00:00Z")) {
		t.Fatalf("a summary asked for a weekly rule must answer this week and say it is weekly, got %+v", asked)
	}
}
