package palace

// Each similarity read ends in one unit event: a caller defect is an INFO
// refusal carrying its typed cause, a read before any rebuild is a noop, and a
// served read is effect observed.

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSimilarityReadsEndInOneUnitEvent(t *testing.T) {
	ctx := context.Background()
	logs := new(unitLogBuffer)
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	a := similarityTestSaveMemory(t, store, "main", "save-a", "a")
	projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(2), slog.Default())
	service := NewSimilarityService(store, projection)

	if _, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: 0}); err == nil {
		t.Fatal("a non-positive memory_id was accepted")
	}
	if _, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: a, Freshness: seam.PalaceSimilarityFreshnessStamped}); err != nil {
		t.Fatalf("stamped read before any rebuild: %v", err)
	}
	if _, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: a, Freshness: seam.PalaceSimilarityFreshnessCurrent}); err != nil {
		t.Fatalf("current read: %v", err)
	}
	if _, err := service.SimilarityStats(ctx, seam.PalaceSimilarityStatsRequest{}); err == nil {
		t.Fatal("a stats request with no database was accepted")
	}

	neighbors := logs.unitEvents(t, "palace.similarity.neighbors")
	if len(neighbors) != 3 {
		t.Fatalf("neighbors events = %d, want one per read (3):\n%v", len(neighbors), neighbors)
	}
	want := []struct{ outcome, effect, level string }{
		{string(seam.UnitOutcomeRefused), string(seam.EffectNone), "INFO"},
		{string(seam.UnitOutcomeNoop), string(seam.EffectNone), "INFO"},
		{string(seam.UnitOutcomeCompleted), string(seam.EffectObserved), "INFO"},
	}
	for i, w := range want {
		ev := neighbors[i]
		if ev[seam.KeyOutcome] != w.outcome || ev[seam.KeyEffectState] != w.effect || ev["level"] != w.level {
			t.Fatalf("read %d ended %v/%v at %v, want %s/%s at %s", i, ev[seam.KeyOutcome], ev[seam.KeyEffectState], ev["level"], w.outcome, w.effect, w.level)
		}
	}
	if cause := unitGroup(neighbors[0], "cause"); cause["code"] != string(seam.CodeProtocolUnqualified) || cause["type"] != "projection_memory_id_invalid" {
		t.Fatalf("refusal cause = %v, want the typed validation cause", cause)
	}
	stats := logs.unitEvents(t, "palace.similarity.stats")
	if len(stats) != 1 || stats[0][seam.KeyOutcome] != string(seam.UnitOutcomeRefused) {
		t.Fatalf("stats events = %v, want one refusal", stats)
	}
}
