package palace

// similarity_async_test.go — regression support for gormlin_bugs:580
// (jeff:228), each failure the scale harness measured at 30k memories: a read
// during a build waited for the whole build (708 s) and a caller that gave up
// threw the build away; every restart built again; a write that changed no
// vector still cost a whole-database pass. Real temporary Stores.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// simcHoldBuilds holds every background build just before its kernel until
// the returned release runs. Cleanup closes the store first, so no build is
// left reading the hook when it is reset.
func simcHoldBuilds(t *testing.T, store *Store) func() {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	similarityBuildHold = func(ctx context.Context) error {
		select {
		case <-gate:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	t.Cleanup(func() {
		release()
		_ = store.Close()
		similarityBuildHold = nil
	})
	return release
}

func simcWaitReady(t *testing.T, p *SimilarityProjection, store *Store) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		built, state, _ := p.Stamp("main")
		current, err := store.CurrentGeneration(context.Background(), "main")
		if err == nil && state == ProjectionReady && built.Digest == current.Digest {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the similarity state never became ready at the current generation")
}

// A read during a build answers at once, typed; the caller giving up does not
// stop the build, which lands by itself.
func TestSimilarityReadDuringBuildIsPromptAndTyped(t *testing.T) {
	f := newSimcFixture(t, 4)
	var ids []int64
	for i := 0; i < 6; i++ {
		ids = append(ids, f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i))))
	}
	release := simcHoldBuilds(t, f.store)
	previous := similarityReadWait
	similarityReadWait = 50 * time.Millisecond
	t.Cleanup(func() { similarityReadWait = previous })

	ctx, cancel := context.WithCancel(context.Background())
	started := time.Now()
	reply, err := f.service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: ids[0],
		Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil {
		t.Fatal(err)
	}
	d := reply.Degradation
	if elapsed := time.Since(started); elapsed > 3*time.Second || reply.State != string(ProjectionRebuilding) || d == nil ||
		d.Mode != seam.PalaceSimilarityDegradationBuilding || d.Cause != "not_built" || d.Phase != "building" ||
		d.Answer != "none" || !strings.HasPrefix(d.OperationID, "simbuild-") || len(reply.Records) != 0 {
		t.Fatalf("read during the build after %s = %+v degradation %+v, want rebuilding with a typed building state", elapsed, reply, d)
	}
	page, err := f.store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "main", MemoryID: ids[0], Direction: "both", Limit: 10})
	if err != nil || page.DerivedState != seam.PalaceSimilarityDegradationBuilding || page.SimilarityBuild == nil ||
		page.SimilarityBuild.OperationID != d.OperationID {
		t.Fatalf("graph query during the build = %q %+v (%v), want similarity_building naming %s", page.DerivedState, page.SimilarityBuild, err, d.OperationID)
	}
	cancel() // the caller gives up; the build is the projection's, not the caller's
	release()
	simcWaitReady(t, f.projection, f.store)
	after := f.neighbors(t, ids[0], 0)
	if after.State != string(ProjectionReady) || len(after.Records) != 5 || after.Degradation != nil {
		t.Fatalf("after the build landed = %+v, want ready with 5 neighbors", after)
	}
	if f.logs.count(`"outcome":"started"`) != 1 || f.logs.count(`"operation":"projection_rebuild"`) != 1 ||
		f.logs.count(`"operation":"degraded_read"`) < 2 {
		t.Fatal("want one build started and finished, and a degraded_read line per degraded read")
	}
}

// A restart adopts the saved copy; a write made while no projection ran (an
// earlier build, say) is caught up row by row from it, exactly.
func TestSimilarityRestartAdoptsTheSavedCopy(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	open := func(withProjection bool) (*Store, *SimilarityProjection, *simcLogBuffer) {
		logs := &simcLogBuffer{}
		store, err := Open(ctx, dir, "main", slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		var p *SimilarityProjection
		if withProjection {
			p = NewSimilarityProjection(store, nil, similarityTestCohortReader(4), slog.New(slog.NewJSONHandler(logs, nil)))
		}
		return store, p, logs
	}
	read := func(store *Store, p *SimilarityProjection, id int64) seam.PalaceSimilarityNeighborsReply {
		reply, err := NewSimilarityService(store, p).SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main",
			MemoryID: id, Limit: 50, Freshness: seam.PalaceSimilarityFreshnessCurrent})
		if err != nil || reply.State != string(ProjectionReady) {
			t.Fatalf("read = %+v (%v), want ready", reply, err)
		}
		return reply
	}
	store, p, _ := open(true)
	var ids []int64
	for i := 0; i < 12; i++ {
		id := similarityTestSaveMemory(t, store, "main", "save-"+string(rune('a'+i)), "m"+string(rune('a'+i)))
		similarityTestSetVector(t, store, "main", id, simcPlane(4, i%2, 2+i%2, 0.95-0.02*float64(i)))
		ids = append(ids, id)
	}
	read(store, p, ids[0])
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, similarityTemporaryDirName, similaritySavedDir, "main.simproj")); err != nil {
		t.Fatalf("no saved copy after Close: %v", err)
	}

	store, p, logs := open(true)
	read(store, p, ids[0])
	if logs.count(`"outcome":"saved_exact"`) != 1 || logs.count(`"outcome":"started"`) != 0 {
		t.Fatal("a restart with nothing changed did not adopt the saved copy, or built")
	}
	_ = store.Close()

	other, _, _ := open(false) // writes no similarity projection sees
	similarityTestSetVector(t, other, "main", ids[3], simcPlane(4, 1, 3, 0.9))
	added := similarityTestSaveMemory(t, other, "main", "save-late", "late")
	similarityTestSetVector(t, other, "main", added, simcPlane(4, 0, 2, 0.97))
	_ = other.Close()

	store, p, logs = open(true)
	read(store, p, ids[0])
	if logs.count(`"outcome":"saved_caught_up"`) != 1 || logs.count(`"changed":2`) == 0 || logs.count(`"outcome":"started"`) != 0 {
		t.Fatal("a restart after two vector writes did not catch the saved copy up row by row")
	}
	view, err := store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	corpus, err := newSimilarityCorpus(ctx, view, similarityTestCohort(4), false)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := similarityBuildInMemory(ctx, corpus, DefaultSimilarityPolicy())
	p.mu.Lock()
	got := p.built["main"].neighbors
	p.mu.Unlock()
	equivCompare(t, "caught up from the saved copy", got, want.neighbors)
}

// A save with no vector yet and a non-exclusionary link change no vector,
// archive flag or exclusion: the write hook restamps, scoring nothing.
func TestSimilarityWriteWithoutVectorChangeDoesNoSimilarityWork(t *testing.T) {
	f := newSimcFixture(t, 4)
	var ids []int64
	for i := 0; i < 6; i++ {
		ids = append(ids, f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i))))
	}
	f.neighbors(t, ids[0], 0)
	before := f.lists(t)
	similarityTestSaveMemory(t, f.store, "main", "save-novector", "no vector yet")
	strength := 0.5
	if _, err := f.store.MutateGraph(context.Background(), seam.PalaceGraphMutation{CommandID: "link", Database: "main",
		Action: seam.PalaceGraphLink, SourceID: ids[0], TargetID: ids[1], RelationType: string(RelationRelatesTo), Strength: &strength}); err != nil {
		t.Fatal(err)
	}
	simcWaitReady(t, f.projection, f.store)
	if f.logs.count(`"mode":"restamp"`) == 0 || f.logs.count(`"mode":"rows"`) != 0 || f.logs.count(`"operation":"projection_rebuild"`) != 1 {
		t.Fatal("a write with no vector change scored rows or rebuilt")
	}
	equivCompare(t, "after writes with no vector change", f.lists(t), before)
}
