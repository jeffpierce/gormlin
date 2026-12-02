package palace

// whiff_database_isolation_test.go — w2miss: one database that is empty,
// unembedded or failing must not cost the other databases their hits. On
// 438aa4c41 the empty database alone degraded every page (anchor-only for
// every database) and the unreadable one failed the run's whole ViewSet.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const isolationPrompt = "why did we raise compositor_frame_budget for the rendering pipeline. Also the vsync stalls."

// fillIsolationDatabase creates database name holding memories, embedded in
// the fixture's cohort unless unembedded.
func fillIsolationDatabase(t *testing.T, f *whiffFixture, name string, memories []whiffFixtureMemory, unembedded bool) {
	t.Helper()
	if _, err := f.store.CreateDatabase(context.Background(), seam.PalaceDatabaseCreate{CommandID: "create-" + name, Name: name}); err != nil {
		t.Fatal(err)
	}
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	engine, err := f.store.readExistingEngineLocked(name)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for i, row := range memories {
		id := int64(i + 1)
		memory := &Memory{ID: id, CreatedAt: at, UpdatedAt: at, MemoryType: "note", Subject: row.subject, Content: row.content}
		if !unembedded {
			memory.Vector, memory.EmbedModel = whiffFixtureVector(row.subject+"\n"+row.content), "fixture:latest"
			memory.EmbedModelVersion, memory.EmbedModelDigest = embeddingInputScheme, whiffFixtureDigest
		}
		engine.Memories[id] = memory
	}
	engine.NextID = int64(len(memories) + 1)
	if err := f.store.saveSnapshotLocked(name); err != nil {
		t.Fatal(err)
	}
}

// failingRecall refuses every recall that names database bad, the way a
// database whose read fails inside recall refuses.
type failingRecall struct {
	inner seam.PalaceRecallService
	bad   string
}

func (r failingRecall) RecallSingle(ctx context.Context, req seam.PalaceRecallSingleRequest) (seam.PalaceRecallPage, error) {
	if req.Database == r.bad {
		return seam.PalaceRecallPage{}, errors.New("read failed")
	}
	return r.inner.RecallSingle(ctx, req)
}

func (r failingRecall) RecallMany(ctx context.Context, req seam.PalaceRecallManyRequest) (seam.PalaceRecallPage, error) {
	if slices.Contains(req.Databases, r.bad) {
		return seam.PalaceRecallPage{}, errors.New("read failed")
	}
	return r.inner.RecallMany(ctx, req)
}

func isolationHits(observation WhiffObservation) []string {
	out := make([]string, 0, len(observation.Payload.Hits))
	for _, hit := range observation.Payload.Hits {
		out = append(out, fmt.Sprintf("%s:%d", hit.Database, hit.MemoryID))
	}
	return out
}

func TestWhiffOneBadDatabaseCostsTheOthersNothing(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"compositor frame budget", "we raised compositor_frame_budget after the vsync stalls in the rendering pipeline"},
		{"rendering pipeline frame drops", "compositor_frame_budget decides when the rendering pipeline drops a frame"},
	}, 20)
	fillIsolationDatabase(t, f, "notes", []whiffFixtureMemory{
		{"vsync stalls", "the vsync stalls came from the rendering pipeline waiting on the compositor"},
		{"garden hose", "the garden hose leaks at the spigot"},
	}, false)
	fillIsolationDatabase(t, f, "codex", nil, false)         // empty: nothing to search
	fillIsolationDatabase(t, f, "raw", []whiffFixtureMemory{ // unembedded
		{"orchard pump", "the orchard pump schedule"}}, true)
	fillIsolationDatabase(t, f, "broken", []whiffFixtureMemory{{"compositor stalls", "rendering pipeline vsync"}}, false)
	fillIsolationDatabase(t, f, "flaky", []whiffFixtureMemory{{"compositor flakes", "rendering pipeline vsync"}}, false)
	// broken's snapshot no longer decodes: every View of it fails.
	if err := os.WriteFile(filepath.Join(f.store.dir, "broken.gob"), []byte("not a snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(recall seam.PalaceRecallService, databases, extra []string) WhiffObservation {
		f.logs.reset()
		ctx, caller := diag.StartUnit(context.Background(), f.log, diag.UnitSpec{Kind: "test.caller", Module: seam.ModulePalaceToolFace})
		defer caller.End(nil)
		return NewWhiffPipeline(WhiffPipelineConfig{Recall: recall, Source: f.store, Embedder: NewStoreWhiffEmbedder(f.store),
			Databases: databases, Extra: extra, Log: f.log}).Run(ctx, isolationPrompt, "")
	}
	healthy := []string{"main", "notes"}
	want := isolationHits(run(f.recall, healthy, nil))
	if len(want) < 2 || !strings.Contains(strings.Join(want, ","), "notes:") {
		t.Fatalf("the healthy profile found too little to compare: %v", want)
	}
	for _, c := range []struct {
		name          string
		recall        seam.PalaceRecallService
		databases     []string
		extra         []string
		failed, empty string
	}{
		// The reviewer's case: 'codex' (empty) added to the profile alone.
		{"profile adds only an empty database", f.recall, []string{"main", "notes", "codex"}, []string{"codex"}, "", "codex"},
		{"profile adds empty, unembedded and unreadable", f.recall,
			[]string{"main", "notes", "codex", "raw", "broken"}, []string{"codex", "raw", "broken"}, "broken", "codex"},
		{"routed roles hold them", f.recall, []string{"main", "codex", "notes", "raw", "broken"}, nil, "broken", "codex"},
		{"recall fails for one routed database", failingRecall{inner: f.recall, bad: "flaky"},
			[]string{"main", "flaky", "notes", "codex"}, nil, "flaky", "codex"},
	} {
		t.Run(c.name, func(t *testing.T) {
			observation := run(c.recall, c.databases, c.extra)
			got := isolationHits(observation)
			t.Logf("hits=%v degraded=%v cause=%q", got, observation.Degraded, observation.DegradedCause)
			if !slices.Equal(got, want) || observation.Degraded {
				t.Fatalf("the healthy databases' hits changed: got %v want %v (degraded=%v cause=%q)",
					got, want, observation.Degraded, observation.DegradedCause)
			}
			empty := false
			for _, record := range f.logs.matching(nil, "whiff database empty") {
				empty = empty || (record.attrs["db"] == c.empty && record.level.String() == "DEBUG")
			}
			whiff := whiffDoneLine(t, f)
			named := c.failed == "" || strings.Contains(whiff.attrs["lost_context"], "@"+c.failed)
			if !empty || !named || whiff.level.String() != "INFO" {
				t.Fatalf("empty database not noted at DEBUG, or the failing one not named on an INFO unit: empty=%v unit=%s", empty, whiff)
			}
		})
	}
}
