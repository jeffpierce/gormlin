package routing

import "testing"

// ChooseByCost: the cheapest priced candidate wins (exact decimals), a tie
// goes to the lower level; with nothing priced the level's own member stands
// and the report says why. The judged effort applies to the model that runs.
func TestChooseByCostTakesTheCheapestPricedCandidate(t *testing.T) {
	pool := Pool{ID: AutoPoolID, Name: AutoPoolName, Members: []Member{
		{Level: intp(0), Effort: EffortAuto}, {Level: intp(1), Effort: EffortAuto}, {Level: intp(2), Effort: EffortAuto}, {Level: intp(3), Effort: EffortAuto}}}
	for i, model := range []string{"haiku", "sonnet", "opus", "fable"} {
		pool.Members[i].Route.VendorModelID = model
	}
	level, _ := Pick(pool, 1, "high", 0, nil)
	report := CostReport{Candidates: []CandidateCost{
		{Member: 1, Model: "sonnet", Level: 1, CostUSD: "0.153"},
		{Member: 2, Model: "opus", Level: 2, Warm: true, TTL: "5m", CostUSD: "0.0480"},
		{Member: 3, Model: "fable", Level: 3, Unpriced: "pricing_rate_missing:cache_write_5m"}}}
	d := ChooseByCost(pool, level, report)
	if d.Chosen != 2 || d.ChosenBy != ChosenByCacheCost || d.Selection != SelectCacheCost || d.Level != 1 || d.Effort != "high" || d.Order[0] != 2 {
		t.Fatalf("decision = %+v", d)
	}
	if got := report.CandidatesText(); got != "[sonnet:1:cold:0.153,opus:2:warm:0.0480,fable:3:cold:unpriced]" {
		t.Fatalf("candidates = %s", got)
	}
	report.Candidates[0].CostUSD = "0.048"
	if d = ChooseByCost(pool, level, report); d.Chosen != 1 {
		t.Fatalf("a tie goes to the lower level: chose %d", d.Chosen)
	}
	none := CostReport{Candidates: []CandidateCost{{Member: 1, Model: "sonnet", Level: 1, Unpriced: "pricing_quote_failed"}}}
	if d = ChooseByCost(pool, level, none); d.Chosen != level.Chosen || d.ChosenBy != ChosenByLevelMember || d.Cost.Why != "no_candidate_priced" {
		t.Fatalf("nothing priced: %+v (why %q)", d, d.Cost.Why)
	}
	// Nothing priced but a warm candidate exists: it beats the cold level member.
	warm := CostReport{Candidates: []CandidateCost{
		{Member: 1, Model: "sonnet", Level: 1, Unpriced: "pricing_rate_missing:input"},
		{Member: 2, Model: "opus", Level: 2, Warm: true, TTL: "5m", Unpriced: "pricing_rate_missing:input"},
		{Member: 3, Model: "fable", Level: 3, Warm: true, TTL: "5m", Unpriced: "pricing_rate_missing:input"}}}
	if d = ChooseByCost(pool, level, warm); d.Chosen != 2 || d.ChosenBy != ChosenByCacheWarm || d.Cost.Why != WhyCacheWarmUnpriced || d.Order[0] != 2 || d.Level != 1 || d.Effort != "high" {
		t.Fatalf("warm unpriced: %+v (why %q)", d, d.Cost.Why)
	}
	// A warm candidate dropped for its window is not eligible.
	warm.Candidates[1].Dropped = WhyAllWouldForceCompaction
	if d = ChooseByCost(pool, level, warm); d.Chosen != 3 {
		t.Fatalf("dropped warm candidate skipped: chose %d", d.Chosen)
	}
	// The level's own member already warm: nothing changes.
	warm.Candidates[0].Warm = true
	if d = ChooseByCost(pool, level, warm); d.Chosen != level.Chosen || d.ChosenBy != ChosenByLevelMember || d.Cost.Why != "no_candidate_priced" {
		t.Fatalf("warm level member: %+v (why %q)", d, d.Cost.Why)
	}
	if got := CostCandidates(pool, 2, 0, nil); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("candidates at or above level 2 = %v", got)
	}
}

func intp(n int) *int { return &n }
