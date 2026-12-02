package palace

// citation_edges_repair_test.go - the backfill on a real temp store: a Palace
// whose citations were written before writes kept edges (modelled by
// stripCitationEdges) shows them all missing in drift; repair dry run counts
// them and writes nothing, apply needs confirm and creates them, a second
// apply creates 0, and drift over more than 16 databases is then empty.

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stripCitationEdges deletes every stored citation row, which is what a
// Palace written by a build without citation edges looks like.
func stripCitationEdges(t *testing.T, store *Store) {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	for name := range store.catalog {
		engine, err := store.readExistingEngineLocked(name)
		if err != nil {
			t.Fatal(err)
		}
		candidate := cloneSnapshot(engine)
		for id := range candidate.Memories {
			applyLocalCitationEdges(candidate, citationSourcePlan{source: MemoryRef{Database: name, ID: id}}, time.Time{}, nil)
		}
		store.engines[name] = candidate
		if err := store.saveSnapshotLocked(name); err != nil {
			t.Fatal(err)
		}
	}
	cross, err := store.crosslinkStateLocked().clone()
	if err != nil {
		t.Fatal(err)
	}
	kept := cross.edges[:0]
	for _, edge := range cross.edges {
		if !isCitationCrosslink(edge) {
			kept = append(kept, edge)
		}
	}
	cross.edges = kept
	if err := store.commitCrosslinkStateLocked(cross); err != nil {
		t.Fatal(err)
	}
}

func citationDriftMissing(t *testing.T, ctx context.Context, store *Store, scope []string) int {
	t.Helper()
	drift, err := NewCitationsService(store, nil).QueryCitations(ctx, seam.PalaceCitationsQuery{Action: "drift", Databases: scope})
	if err != nil {
		t.Fatalf("drift over %d databases: %v", len(scope), err)
	}
	missing := 0
	for _, entry := range drift.Drift {
		missing += len(entry.Missing) + len(entry.Extra)
	}
	return missing
}

func TestCitationRepairBackfillsDriftIdempotently(t *testing.T) {
	ctx, store, _ := citationEdgeStore(t, slog.Default())
	scope := []string{"prime", "vault"}
	for i := 0; i < 16; i++ {
		name := fmt.Sprintf("extra%02d", i)
		citationCreateDatabase(t, store, name)
		scope = append(scope, name)
	}
	citationSaveMemory(t, ctx, store, "a", "prime", 0, "", "cites prime:1 and vault:1", "and dangling vault:404")
	citationSaveMemory(t, ctx, store, "b", "vault", 0, "", "cites prime:1", "body")
	citationSaveMemory(t, ctx, store, "c", "extra03", 0, "", "cites vault:1 and prime:2", "body")
	if missing := citationDriftMissing(t, ctx, store, scope); missing != 0 {
		t.Fatalf("drift after writes = %d, want 0: the writes stored every edge", missing)
	}
	stripCitationEdges(t, store)
	const want = 5 // prime:2->prime:1, prime:2->vault:1, vault:2->prime:1, extra03:1->vault:1, extra03:1->prime:2
	if missing := citationDriftMissing(t, ctx, store, scope); missing != want {
		t.Fatalf("drift on a legacy Palace over %d databases = %d, want %d", len(scope), missing, want)
	}

	dry, err := store.RepairCitations(ctx, seam.PalaceCitationsRepairRequest{Databases: scope, DryRun: true})
	if err != nil || dry.Applied || dry.Created != want || dry.Dangling != 1 {
		t.Fatalf("dry run = %+v, %v; want created %d, dangling 1, not applied", dry, err, want)
	}
	if missing := citationDriftMissing(t, ctx, store, scope); missing != want {
		t.Fatalf("dry run wrote: drift = %d, want %d", missing, want)
	}
	if _, err := store.RepairCitations(ctx, seam.PalaceCitationsRepairRequest{Databases: scope}); err == nil || errorCause(err) != "citation_repair_unconfirmed" {
		t.Fatalf("apply without confirm: %v, want citation_repair_unconfirmed", err)
	}
	applied, err := store.RepairCitations(ctx, seam.PalaceCitationsRepairRequest{Databases: scope, Confirm: true})
	if err != nil || !applied.Applied || applied.Created != want {
		t.Fatalf("apply = %+v, %v; want created %d", applied, err, want)
	}
	again, err := store.RepairCitations(ctx, seam.PalaceCitationsRepairRequest{Databases: scope, Confirm: true})
	if err != nil || again.Created != 0 || again.Removed != 0 {
		t.Fatalf("second apply = %+v, %v; want created 0 removed 0", again, err)
	}
	if missing := citationDriftMissing(t, ctx, store, scope); missing != 0 {
		t.Fatalf("drift after backfill = %d, want 0", missing)
	}
	t.Logf("backfill over %d databases: dry run %d, apply %d, second apply %d", len(scope), dry.Created, applied.Created, again.Created)
}
