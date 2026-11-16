package palace

// index_coverage_test.go — targeted regression support for the counting rules
// and the current/stamped freshness split, against a View built from a
// hand-built test snapshot (never the live profile). Not the witness: the real
// demonstration is against a fixture store through the operator surface.

import (
	"context"
	"log/slog"
	"math"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func indexCoverageFixture() *snapshotData {
	return &snapshotData{Name: "fixture", Memories: map[int64]*Memory{
		1: {ID: 1, Foundational: true, Vector: []float32{0.1, 0.2, 0.3, 0.4},
			EmbedModel: "nomic-embed-text", EmbedModelVersion: "subject+content-v2", EmbedModelDigest: "digestA"},
		2: {ID: 2, IsArchived: true, Vector: []float32{0.5, 0.6, 0.7, 0.8},
			EmbedModel: "nomic-embed-text", EmbedModelVersion: "subject+content-v2", EmbedModelDigest: "digestA"},
		3: {ID: 3}, // no vector at all: missing
		4: {ID: 4, Vector: []float32{1, 1, 1, 1},
			EmbedModel: "other-model", EmbedModelVersion: "scheme-v1", EmbedModelDigest: "digestB"}, // an other cohort
		5: {ID: 5, Vector: []float32{2, 2}, EmbedModel: "legacy-model"}, // digest-less: legacy_unrecorded
		6: {ID: 6, Vector: []float32{float32(math.NaN())}},              // stored but not finite
	}}
}

var pinnedFixtureCohort = VectorCohort{Model: "nomic-embed-text", InputScheme: "subject+content-v2", ModelDigest: "digestA", Dimensions: 4}

func TestIndexCoverageRebuildCounts(t *testing.T) {
	ctx := context.Background()
	view := newStoreView("fixture", Generation{Database: "fixture", Sequence: 1, Digest: "d1"}, indexCoverageFixture(), slog.Default())
	defer view.Release()

	cov := NewIndexCoverage(slog.Default())
	cov.SetPinnedCohort(pinnedFixtureCohort, 7)
	if err := cov.Rebuild(ctx, view); err != nil {
		t.Fatal(err)
	}
	gen, state, built := cov.Stamp("fixture")
	if state != ProjectionReady || gen.Digest != "d1" || built.Cohort != pinnedFixtureCohort || built.ConfigRevision != 7 {
		t.Fatalf("stamp = %+v, %v, %+v", gen, state, built)
	}

	cov.mu.Lock()
	st := cov.states["fixture"]
	cov.mu.Unlock()
	if st.counts.Memories != 6 || st.counts.Archived != 1 || st.counts.Foundational != 1 {
		t.Fatalf("population counts = %+v", st.counts)
	}
	if st.counts.Embedded != 2 || st.counts.Missing != 1 || st.counts.NonFinite != 1 || st.counts.LegacyUnrecorded != 1 {
		t.Fatalf("cohort counts = %+v", st.counts)
	}
	if len(st.counts.OtherCohorts) != 1 || st.counts.OtherCohorts[0].Memories != 1 || st.counts.OtherCohorts[0].Cohort.ModelDigest != "digestB" {
		t.Fatalf("other cohorts = %+v", st.counts.OtherCohorts)
	}
	if len(st.missingSample) != 1 || st.missingSample[0] != 3 {
		t.Fatalf("missing sample = %v, want [3]", st.missingSample)
	}
	if len(st.legacySample) != 1 || st.legacySample[0] != 5 {
		t.Fatalf("legacy sample = %v, want [5]", st.legacySample)
	}

	reply := cov.reply("fixture", st, 10)
	if reply.CoveragePercent == nil || math.Abs(*reply.CoveragePercent-33.33333333333333) > 0.0001 {
		t.Fatalf("coverage percent = %v", reply.CoveragePercent)
	}
	if len(reply.MissingSample) != 1 || reply.MissingSampleComplete != 1 {
		t.Fatalf("missing sample page = %+v", reply)
	}

	// An empty database reports 0/0 with no coverage_percent at all, never a
	// zero pretending to be a percentage of nothing.
	empty := &indexCoverageState{state: ProjectionReady}
	if got := cov.reply("empty", empty, 0); got.CoveragePercent != nil {
		t.Fatalf("empty database produced a coverage_percent: %+v", got)
	}
}

// A cohort or configuration change is a discard and a rebuild, never a
// stale-as-ready.
func TestIndexCoverageCohortChangeDiscardsBuiltState(t *testing.T) {
	ctx := context.Background()
	cov := NewIndexCoverage(slog.Default())
	cov.SetPinnedCohort(pinnedFixtureCohort, 1)
	view := newStoreView("fixture", Generation{Database: "fixture", Sequence: 1, Digest: "d1"}, indexCoverageFixture(), slog.Default())
	if err := cov.Rebuild(ctx, view); err != nil {
		t.Fatal(err)
	}
	view.Release()
	if _, _, built := cov.Stamp("fixture"); built.Cohort != pinnedFixtureCohort || built.ConfigRevision != 1 {
		t.Fatalf("built under = %+v", built)
	}

	other := VectorCohort{Model: "nomic-embed-text-2", InputScheme: "subject+content-v2", ModelDigest: "digestC", Dimensions: 4}
	cov.SetPinnedCohort(other, 2)
	view2 := newStoreView("fixture", Generation{Database: "fixture", Sequence: 1, Digest: "d1"}, indexCoverageFixture(), slog.Default())
	defer view2.Release()
	if err := cov.Rebuild(ctx, view2); err != nil {
		t.Fatal(err)
	}
	_, state, built := cov.Stamp("fixture")
	if state != ProjectionReady || built.Cohort != other || built.ConfigRevision != 2 {
		t.Fatalf("built under after cohort change = %+v, %v", built, state)
	}
	cov.mu.Lock()
	embedded := cov.states["fixture"].counts.Embedded
	cov.mu.Unlock()
	if embedded != 0 {
		t.Fatalf("the previous cohort's embedded count survived a cohort change: %d", embedded)
	}
}

type fakeIndexCoverageSource struct {
	names []string
	snap  *snapshotData
	gen   Generation
}

func (f *fakeIndexCoverageSource) DatabaseNames(context.Context) ([]string, error) {
	return f.names, nil
}

// generationFor names the requested database on the fixture generation, as
// the Store's own views and generations always do.
func (f *fakeIndexCoverageSource) generationFor(database string) Generation {
	gen := f.gen
	gen.Database = database
	return gen
}

func (f *fakeIndexCoverageSource) AcquireView(_ context.Context, database string) (View, error) {
	for _, name := range f.names {
		if name == database {
			return newStoreView(database, f.generationFor(database), f.snap, nil), nil
		}
	}
	return nil, projectionUnavailable("no such database", CauseProjectionUnavailable)
}

func (f *fakeIndexCoverageSource) AcquireViews(context.Context, []string) (ViewSet, error) {
	return nil, projectionUnavailable("not supported by this fixture", CauseProjectionUnavailable)
}

func (f *fakeIndexCoverageSource) CurrentGeneration(_ context.Context, database string) (Generation, error) {
	return f.generationFor(database), nil
}

func TestIndexCoverageReadFreshnessAndFailure(t *testing.T) {
	ctx := context.Background()
	source := &fakeIndexCoverageSource{names: []string{"fixture"}, snap: indexCoverageFixture(),
		gen: Generation{Database: "fixture", Sequence: 3, Digest: "d3"}}
	cov := NewIndexCoverage(slog.Default())
	cov.SetPinnedCohort(pinnedFixtureCohort, 9)

	// Never built, freshness=stamped: an honest empty state, not an error.
	stamped, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{Database: "fixture", Freshness: "stamped"})
	if err != nil || stamped.State != string(ProjectionEmpty) || stamped.Memories != 0 {
		t.Fatalf("unbuilt stamped read = %+v, %v", stamped, err)
	}

	// freshness=current rebuilds first.
	current, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{Database: "fixture", Freshness: "current", SampleLimit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if current.State != string(ProjectionReady) || current.Embedded != 2 || current.Missing != 1 || current.Memories != 6 {
		t.Fatalf("current read = %+v", current)
	}
	if len(current.MissingSample) != 1 {
		t.Fatalf("missing sample page = %+v", current.MissingSample)
	}

	// A now-built database answers stamped without touching the source again.
	stamped2, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{Database: "fixture", Freshness: "stamped"})
	if err != nil || stamped2.Generation.Digest != "d3" || stamped2.Embedded != 2 {
		t.Fatalf("stamped read after build = %+v, %v", stamped2, err)
	}

	// An uncatalogued database is projection_unavailable, never a zeroed report.
	if _, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{Database: "absent"}); err == nil {
		t.Fatal("an uncatalogued database was accepted")
	} else if typed, ok := err.(seam.TypedError); !ok || typed.UnderlyingCause.Type != CauseProjectionUnavailable {
		t.Fatalf("uncatalogued database error = %v", err)
	}

	// An out-of-range sample_limit and a blank database are refused, not
	// silently clamped.
	if _, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{Database: "fixture", SampleLimit: 101}); err == nil {
		t.Fatal("an out-of-range sample_limit was accepted")
	}
	if _, err := cov.Read(ctx, source, seam.PalaceIndexCoverageQuery{Database: ""}); err == nil {
		t.Fatal("a blank database was accepted")
	}
}
