package goalruntime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordedUsage answers like the usage store: a request still running is
// reserved with no counters yet.
type recordedUsage struct {
	views map[seam.OpaqueID]seam.UsageAttemptView
	fail  error
}

func (u *recordedUsage) AttemptsByID(_ context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	if u.fail != nil {
		return nil, u.fail
	}
	var out []seam.UsageAttemptView
	for _, id := range ids {
		if view, ok := u.views[id]; ok {
			out = append(out, view)
		}
	}
	return out, nil
}

// counted is a finished request as the usage store holds it: input includes
// its cache reads and cache writes, and the total is input plus output.
func counted(id string, read, write, fresh, output int64) seam.UsageAttemptView {
	input := read + write + fresh
	total := input + output
	return seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: seam.OpaqueID(id)}, Coverage: "complete",
		Counters: seam.UsageCounters{InputTokens: &input, OutputTokens: &output, CacheReadTokens: &read, CacheWriteTokens: &write, TotalTokens: &total}}
}

// The evidence: a goal with a 10,000,000 token budget was blocked at a turn
// boundary because six Jobs workers linked seconds earlier had no counters yet.
// The goal is judged on what is measured, counting tokens not read from cache.
func TestGoalBudgetJudgedOnMeasuredNotCachedTokens(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	diagHandler := diag.New(slog.NewJSONHandler(&logs, nil))
	diagHandler.SetLevel(slog.LevelInfo) // the boundary line is INFO; at the WARN default it does not print
	store := goals.NewStore(h, originalTarget{}, slog.New(diagHandler))
	r := New(store, nil)
	usage := &recordedUsage{views: map[seam.OpaqueID]seam.UsageAttemptView{}}
	r.SetUsageReader(usage)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "phase 2", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord},
		Budgets: []seam.GoalBudget{{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Limit: "10000000", Unit: "tokens"}}}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	created, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	boundary := func(op string) (seam.GoalContinuationDecision, seam.GoalView) {
		t.Helper()
		logs.Reset()
		page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", StandingAgentID: "a1", Limit: 1})
		if err != nil || len(page.Goals) != 1 {
			t.Fatalf("read: %v", err)
		}
		at := time.Now().UTC()
		decision, err := r.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: seam.OpaqueID(op),
			ObservedAt: at, Budgets: r.budgetObservations(ctx, page.Goals[0], at)})
		if err != nil {
			t.Fatalf("boundary %s: %v", op, err)
		}
		page, _ = r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", StandingAgentID: "a1", Limit: 1})
		return decision, page.Goals[0]
	}
	link := func(id, role string) {
		t.Helper()
		if err := r.AttributeUsageAttempt(ctx, created.GoalID, created.Revision, seam.OpaqueID(id), role); err != nil {
			t.Fatal(err)
		}
	}
	measured := func(d seam.GoalContinuationDecision) seam.GoalBudgetObservation {
		t.Helper()
		if len(d.BudgetObservations) != 1 {
			t.Fatalf("budget observations: %+v", d.BudgetObservations)
		}
		return d.BudgetObservations[0]
	}

	// No linked request yet: the goal is at zero.
	d, view := boundary("b0")
	if o := measured(d); view.State != seam.GoalActive || o.State != "within_limit" || valueOrEmpty(o.ObservedValue) != "0" {
		t.Fatalf("empty goal: state %s observation %+v", view.State, o)
	}

	// 15 primary requests counted, 6 Jobs workers still running (21 linked).
	var total, read int64
	add := func(view seam.UsageAttemptView) {
		usage.views[view.Attribution.AttemptID] = view
		total, read = total+*view.Counters.TotalTokens, read+*view.Counters.CacheReadTokens
	}
	for i := 1; i <= 15; i++ {
		id := fmt.Sprintf("p%d", i)
		link(id, "primary")
		if i < 15 {
			add(counted(id, 290000, 8996, 4, 1000))
		} else {
			add(counted(id, 389000, 9230, 4, 1000))
		}
	}
	for i := 1; i <= 6; i++ {
		id := fmt.Sprintf("d%d", i)
		link(id, "delegated")
		usage.views[seam.OpaqueID(id)] = seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: seam.OpaqueID(id)}, Coverage: "unavailable"}
	}
	if total != 4599234 {
		t.Fatalf("fixture total %d, the evidence measured 4599234", total)
	}
	d, view = boundary("b1")
	o := measured(d)
	if view.State != seam.GoalActive || d.Outcome == seam.GoalBoundaryCoverageUnavailable || o.State != "within_limit" || o.Coverage != "partial" ||
		o.LinkedRequests != 21 || o.RequestsWithoutCounters != 6 || valueOrEmpty(o.ObservedValue) != "150234" || valueOrEmpty(o.CacheReadExcluded) != "4449000" {
		t.Fatalf("partial count blocked or mis-measured: state %s decision %+v observation %+v", view.State, d, o)
	}
	line := logs.String()
	for _, want := range []string{`"msg":"goal continuation boundary observed"`, `"module":"goals"`, `"measured_value":"150234"`, `"requests_without_counters":6`, `"linked_requests":21`, `"cache_read_excluded":"4449000"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("boundary line at the info level lacks %s:\n%s", want, line)
		}
	}

	// All 97 requests counted: 16,619,932 total, 15,409,725 read from cache.
	for i := 1; i <= 82; i++ {
		id := fmt.Sprintf("o%d", i)
		if i <= 6 {
			id = fmt.Sprintf("d%d", i)
		} else {
			link(id, "delegated")
		}
		if i < 82 {
			add(counted(id, 133000, 11996, 4, 1000))
		} else {
			add(counted(id, 187725, 6271, 4, 698))
		}
	}
	if total != 16619932 || read != 15409725 {
		t.Fatalf("fixture total %d read %d, the evidence holds 16619932 and 15409725", total, read)
	}
	d, view = boundary("b2")
	if o = measured(d); view.State != seam.GoalActive || o.Coverage != "complete" || valueOrEmpty(o.ObservedValue) != "1210207" || o.Counts != seam.GoalTokenBudgetCounts {
		t.Fatalf("full count: state %s observation %+v", view.State, o)
	}

	// One failed read is measured again at the next boundary; two in a row block.
	usage.fail = errors.New("usage log locked by another writer")
	if d, view = boundary("b3"); view.State != seam.GoalActive || measured(d).Unmeasured != seam.GoalBudgetUsageUnreadable {
		t.Fatalf("one failed read: state %s decision %+v", view.State, d)
	}
	d, view = boundary("b4")
	if view.State != seam.GoalBlocked || view.Blocker == nil || view.Blocker.Kind != goals.BlockerBudgetUsageUnreadable || !strings.Contains(view.Blocker.Cause, "usage log locked") {
		t.Fatalf("repeated failed read: state %s blocker %+v", view.State, view.Blocker)
	}
	if line = logs.String(); !strings.Contains(line, `"level":"WARN"`) || !strings.Contains(line, `"blocker_kind":"budget_usage_unreadable"`) {
		t.Fatalf("blocked line:\n%s", line)
	}
	usage.fail = nil
	if _, err = r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume, GoalID: created.GoalID, GoalRevision: view.Revision}, operator); err != nil {
		t.Fatal(err)
	}

	// A measured total over the limit uses the budget up.
	link("big", "delegated")
	add(counted("big", 0, 0, 8800000, 0))
	d, view = boundary("b5")
	if o = measured(d); view.State != seam.GoalBudgetExhausted || o.State != "exhausted" || valueOrEmpty(o.ObservedValue) != "10010207" {
		t.Fatalf("over the limit: state %s observation %+v", view.State, o)
	}
	if line = logs.String(); !strings.Contains(line, `"level":"WARN"`) || !strings.Contains(line, `"state":"budget_exhausted"`) {
		t.Fatalf("exhausted line:\n%s", line)
	}

	// A cache-read count larger than its input is a counter fault: the request
	// counts its output and cache writes. No cache figure subtracts nothing.
	input, cache, write, output := int64(100), int64(500), int64(20), int64(7)
	fault := attemptTokens(seam.UsageAttemptView{Coverage: "complete", Counters: seam.UsageCounters{InputTokens: &input, CacheReadTokens: &cache, CacheWriteTokens: &write, OutputTokens: &output}})
	if !fault.fault || fault.counted != 27 || fault.cacheRead != 80 {
		t.Fatalf("counter fault: %+v", fault)
	}
	whole := int64(107)
	if plain := attemptTokens(seam.UsageAttemptView{Coverage: "complete", Counters: seam.UsageCounters{InputTokens: &input, OutputTokens: &output, TotalTokens: &whole}}); plain.counted != 107 || !plain.full {
		t.Fatalf("no cache figure: %+v", plain)
	}
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
