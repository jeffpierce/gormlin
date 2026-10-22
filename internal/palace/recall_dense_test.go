package palace

// Provenance: ported from gormlin-app internal/palace/dense_candidates_test.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Same
// header as recall_dense.go. Adaptation: the quarry drove an Engine directly
// (e.Set, e.DenseCandidates); this drives the seam instead — a storeView
// built from a hand-assembled snapshotData (the seam ruling 51 "fresh
// embedded store" fixture, without requiring a live Ollama embedder), a
// fixed VectorCohort, and an explicit stage-2 pool. The
// access-stats-untouched assertion drops: recall_dense.go touches no
// AccessCount field at all (there is no Engine to mutate), so there is
// nothing left to assert unchanged.

import (
	"context"
	"math"
	"testing"
)

var denseTestCohort = VectorCohort{Model: "test-model", InputScheme: "text", ModelDigest: "digest-1", Dimensions: 2}

func denseTestMemory(id int64, subject string, vector []float32) *Memory {
	m := &Memory{ID: id, Subject: subject, Vector: vector}
	if len(vector) > 0 {
		m.EmbedModel = denseTestCohort.Model
		m.EmbedModelVersion = denseTestCohort.InputScheme
		m.EmbedModelDigest = denseTestCohort.ModelDigest
	}
	return m
}

func denseTestView(memories ...*Memory) View {
	snap := &snapshotData{Memories: make(map[int64]*Memory, len(memories))}
	for _, m := range memories {
		snap.Memories[m.ID] = m
	}
	return newStoreView("dense-test", Generation{Database: "dense-test", Sequence: 1, Digest: "d"}, snap, nil)
}

func TestDenseCandidatesRawCosineAndPoolExclusion(t *testing.T) {
	ctx := context.Background()
	best := denseTestMemory(1, "best", []float32{1, 0})
	second := denseTestMemory(2, "second", []float32{0.6, 0.8})
	missing := denseTestMemory(3, "missing", nil)
	mismatch := &Memory{ID: 4, Subject: "other model", Vector: []float32{1, 0, 0}}
	notInPool := denseTestMemory(5, "excluded by stage 2", []float32{1, 0})
	view := denseTestView(best, second, missing, mismatch, notInPool)

	pool := map[int64]Memory{1: *best, 2: *second, 3: *missing, 4: *mismatch}
	report, err := DenseCandidates(ctx, view, denseTestCohort, pool, []float32{1, 0}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Candidates) != 2 {
		t.Fatalf("candidate count = %d, want 2", len(report.Candidates))
	}
	if report.Candidates[0].ID != 1 || report.Candidates[1].ID != 2 {
		t.Fatalf("candidate IDs = %d, %d, want 1, 2", report.Candidates[0].ID, report.Candidates[1].ID)
	}
	if got := report.Candidates[0].RawCosine; math.Abs(got-1) > 1e-6 {
		t.Errorf("best raw cosine = %v, want 1", got)
	}
	if got := report.Candidates[1].RawCosine; math.Abs(got-0.6) > 1e-6 {
		t.Errorf("second raw cosine = %v, want 0.6", got)
	}
	if report.Candidates[0].Cohort != denseTestCohort {
		t.Errorf("cohort = %+v, want %+v", report.Candidates[0].Cohort, denseTestCohort)
	}
}

func TestDenseCandidatesStableTies(t *testing.T) {
	ctx := context.Background()
	first := denseTestMemory(1, "first", []float32{0, 1})
	second := denseTestMemory(2, "second", []float32{0, -1})
	view := denseTestView(first, second)
	pool := map[int64]Memory{1: *first, 2: *second}

	for run := 0; run < 10; run++ {
		report, err := DenseCandidates(ctx, view, denseTestCohort, pool, []float32{1, 0}, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Candidates) != 2 {
			t.Fatalf("run %d: candidate count = %d, want 2", run, len(report.Candidates))
		}
		if report.Candidates[0].ID != 1 || report.Candidates[1].ID != 2 {
			t.Fatalf("run %d: tie order = %d, %d, want 1, 2", run, report.Candidates[0].ID, report.Candidates[1].ID)
		}
	}
}

func TestDenseCandidatesZeroNormQueryYieldsNoCandidates(t *testing.T) {
	ctx := context.Background()
	m := denseTestMemory(1, "any", []float32{1, 0})
	view := denseTestView(m)
	pool := map[int64]Memory{1: *m}

	report, err := DenseCandidates(ctx, view, denseTestCohort, pool, []float32{0, 0}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Candidates) != 0 {
		t.Fatalf("candidates = %+v, want none for a zero-norm query", report.Candidates)
	}
}

func TestDenseCandidatesNonPositiveKYieldsNoCandidates(t *testing.T) {
	ctx := context.Background()
	m := denseTestMemory(1, "any", []float32{1, 0})
	view := denseTestView(m)
	pool := map[int64]Memory{1: *m}

	report, err := DenseCandidates(ctx, view, denseTestCohort, pool, []float32{1, 0}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Candidates) != 0 {
		t.Fatalf("candidates = %+v, want none for k<=0", report.Candidates)
	}
}
