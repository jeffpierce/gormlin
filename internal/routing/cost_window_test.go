package routing

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type fixedCosts struct{ report CostReport }

func (f fixedCosts) Costs(context.Context, seam.OpaqueID, Pool, []int, PendingInput) CostReport {
	return f.report
}

func windowPool() Pool {
	pool := Pool{ID: AutoPoolID, Name: AutoPoolName, Members: []Member{
		{Level: intp(1), Effort: EffortAuto}, {Level: intp(1), Effort: EffortAuto}, {Level: intp(2), Effort: EffortAuto}}}
	for i, model := range []string{"haiku", "sonnet", "opus"} {
		pool.Members[i].Route.VendorModelID = model
	}
	return pool
}

func windowReport() CostReport {
	return CostReport{Inputs: CostInputs{PrefixTokens: 140_000, NewInputTokens: 6_000, PendingTokens: 4_000}, Candidates: []CandidateCost{
		{Member: 0, Model: "haiku", Level: 1, CostUSD: "0.10"},
		{Member: 1, Model: "sonnet", Level: 1, CostUSD: "0.30"},
		{Member: 2, Model: "opus", Level: 2, CostUSD: "0.50"}}}
}

// windows: haiku's window is 100k unless full is true; the others hold 150k+.
func windows(full bool) WindowSource {
	return func(_ context.Context, member int, size int64) CandidateWindow {
		w := map[int]int64{0: 100_000, 1: 1_000_000, 2: 1_000_000}[member]
		if full && member == 0 {
			w = 400_000
		}
		return CandidateWindow{Tokens: w, Usable: w / 2, Source: "route_inventory", Forces: size > w/2}
	}
}

func pick(t *testing.T, ws WindowSource) Decision {
	t.Helper()
	d, err := PickPriced(context.Background(), windowPool(), 1, "high", 0, nil,
		Priced{Costs: fixedCosts{windowReport()}, Windows: ws})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A cheaper candidate whose window is below the costed size is dropped, and
// the cheapest one that fits wins; the dropped one stays listed with why.
func TestWindowTooSmallCandidateIsDropped(t *testing.T) {
	d := pick(t, windows(false))
	if d.Chosen != 1 || d.ChosenBy != ChosenByCacheCost {
		t.Fatalf("chose %d by %s", d.Chosen, d.ChosenBy)
	}
	text := d.Cost.CandidatesText()
	if !strings.Contains(text, "haiku:1:cold:0.10:window=100000/usable=50000:dropped=would_force_compaction") || d.Cost.Dropped() != 1 {
		t.Fatalf("candidates = %s", text)
	}
}

// With the full window chosen the same candidate stays in and is priced.
func TestFullWindowKeepsTheCandidate(t *testing.T) {
	d := pick(t, windows(true))
	if d.Chosen != 0 || d.Cost.Dropped() != 0 {
		t.Fatalf("chose %d, dropped %d: %s", d.Chosen, d.Cost.Dropped(), d.Cost.CandidatesText())
	}
}

// Every candidate dropped: the level's own member runs and the reason says why.
func TestAllCandidatesForceCompactionFallsBackToTheLevelMember(t *testing.T) {
	all := func(_ context.Context, _ int, _ int64) CandidateWindow {
		return CandidateWindow{Tokens: 10_000, Usable: 5_000, Source: "route_inventory", Forces: true}
	}
	d := pick(t, all)
	level, _ := Pick(windowPool(), 1, "high", 0, nil)
	if d.Chosen != level.Chosen || d.ChosenBy != ChosenByLevelMember || d.Cost.Why != WhyAllWouldForceCompaction {
		t.Fatalf("chose %d by %s why %q", d.Chosen, d.ChosenBy, d.Cost.Why)
	}
}

// An unresolved window is not a reason to drop: it is logged as unknown.
func TestUnknownWindowIsNotDropped(t *testing.T) {
	unknown := func(_ context.Context, _ int, _ int64) CandidateWindow {
		return CandidateWindow{Unknown: "route_inventory_stale", Forces: true}
	}
	d := pick(t, unknown)
	if d.Chosen != 0 || d.Cost.Dropped() != 0 || !strings.Contains(d.Cost.CandidatesText(), "haiku:1:cold:0.10:window=unknown") {
		t.Fatalf("chose %d: %s", d.Chosen, d.Cost.CandidatesText())
	}
}
