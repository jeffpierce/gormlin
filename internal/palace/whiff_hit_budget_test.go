package palace

import "testing"

// Adding a database to a profile never pushes out what the routed roles
// showed without it: the 10:32 'Artifacts looks a little janky' shape, where
// three better-ranked gormlin_bugs hits displaced prime:363 (a memory the top
// hit cites) under round 1's flat cap of 5.
func TestWhiffBudgetAddedDatabaseKeepsRoutedHits(t *testing.T) {
	direct := func(db string, id int64) WhiffCandidate { return WhiffCandidate{Database: db, MemoryID: id} }
	routed := []WhiffCandidate{direct("prime", 412), direct("gormlin", 35), direct("jeff", 82),
		direct("gormlin", 301), direct("gormlin", 297), direct("prime", 559)}
	pull := direct("prime", 363)
	owners := map[whiffCandidateKey]string{{database: "prime", memoryID: 363}: ""}

	without := NewWhiffPipeline(WhiffPipelineConfig{Databases: []string{"prime", "jeff", "gormlin"}})
	base := without.selectWhiffBudget(&whiffRun{}, append(append([]WhiffCandidate{}, routed...), pull), owners)

	with := NewWhiffPipeline(WhiffPipelineConfig{Databases: []string{"prime", "jeff", "gormlin", "gormlin_bugs"},
		Extra: []string{"gormlin_bugs"}})
	bugs := []WhiffCandidate{direct("gormlin_bugs", 529), direct("gormlin_bugs", 322), direct("gormlin_bugs", 62),
		direct("gormlin_bugs", 506)}
	ranked := append(append(append([]WhiffCandidate{}, bugs...), routed...), pull)
	run := &whiffRun{}
	kept := with.selectWhiffBudget(run, ranked, owners)

	shown := map[whiffCandidateKey]bool{}
	for _, c := range kept {
		shown[whiffCandidateKey{database: c.Database, memoryID: c.MemoryID}] = true
	}
	for _, c := range base {
		if !shown[whiffCandidateKey{database: c.Database, memoryID: c.MemoryID}] {
			t.Fatalf("adding gormlin_bugs pushed out %s:%d; kept %+v", c.Database, c.MemoryID, kept)
		}
	}
	if !shown[whiffCandidateKey{database: "prime", memoryID: 363}] {
		t.Fatal("the pulled-in prime:363 was not shown")
	}
	if got := run.budget.hits; got.MaxHits != 12 || got.DroppedExtraBudget != 1 || got.DroppedOverQuota != 1 {
		t.Fatalf("budget = %+v, want cap 12, one gormlin_bugs hit over its share, one routed hit over the base", got)
	}
}
