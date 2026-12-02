//go:build !palacescale

package palace

// engine_cow_test.go - a commit copies only the maps it writes
// (gormlin_bugs:581). A graph link publishes an engine that still shares every
// map but the edge indexes with the engine it replaced; an index run's
// progress step shares every run's targets; a target change copies that run's
// targets and no other run's. Each publish logs one DEBUG "palace commit copy"
// line naming what it copied. (engine_cow_verify_test.go checks, for every
// commit of every test, that nothing was written without being copied.)

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCommitsCopyOnlyTheMapsTheyWrite(t *testing.T) {
	ctx := context.Background()
	store, _, logs := stateTestStore(t)
	a := engineTestSave(t, store, "a", "alpha", "alpha body")
	b := engineTestSave(t, store, "b", "beta", "beta body")
	if err := engineTestIndexRun(ctx, store); err != nil {
		t.Fatal(err)
	}
	before, _ := publishedNow(store, "main")
	graphTestLink(t, store, seam.PalaceGraphMutation{CommandID: "ab", Action: "link", SourceID: a, TargetID: b, RelationType: "relates_to"})
	after, _ := publishedNow(store, "main")
	if !sameMap(before.Memories, after.Memories) || !sameMap(before.AutoEmbeds, after.AutoEmbeds) ||
		!sameMap(before.EmbeddingReceipts, after.EmbeddingReceipts) || !sameMap(before.IndexRuns, after.IndexRuns) {
		t.Fatal("a graph link copied a map it does not write")
	}
	if sameMap(before.OutEdges, after.OutEdges) || sameMap(before.InEdges, after.InEdges) {
		t.Fatal("a graph link wrote edge indexes it shares with the engine it replaced")
	}
	if !strings.Contains(logs.String(), `msg="palace commit copy" module=palace operation=graph_mutation database=main`) ||
		!strings.Contains(logs.String(), "maps_copied=out_edges,in_edges entries_copied=") {
		t.Fatalf("no commit copy line for the link:\n%s", logs.String())
	}

	owner := newIndexService(ctx, store)
	var runs []string
	for id := range after.IndexRuns {
		runs = append(runs, id)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %v, want the fixture's one", runs)
	}
	fields, err := owner.persistRunFields("main", runs[0], func(run *indexRun) { run.LastError = "progress" })
	if err != nil {
		t.Fatal(err)
	}
	stepped, _ := publishedNow(store, "main")
	if !sameMap(stepped.IndexRuns[runs[0]].Targets, after.IndexRuns[runs[0]].Targets) || fields.LastError != "progress" {
		t.Fatal("a progress step copied the run's targets")
	}
	if _, err := owner.persistTarget("main", runs[0], a, "failed", "test_failure", "test"); err != nil {
		t.Fatal(err)
	}
	failed, _ := publishedNow(store, "main")
	if sameMap(failed.IndexRuns[runs[0]].Targets, stepped.IndexRuns[runs[0]].Targets) ||
		failed.IndexRuns[runs[0]].Targets[a].State != "failed" || stepped.IndexRuns[runs[0]].Targets[a].State == "failed" {
		t.Fatal("a target change did not copy the run's targets, or wrote the published ones")
	}
	if !sameMap(failed.Memories, after.Memories) {
		t.Fatal("an index-run commit copied the memory map")
	}
}
