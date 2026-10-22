package palace

// index_coverage_embedded_archived_test.go — the regression for the gap
// docs/claude-code-palace-2f-result-2026-09-22.md records against this projection:
// "add an `EmbeddedArchived` counter to `index_coverage.go`'s pinned `EachVector`
// pass, thread through `PalaceIndexCoverageReply`, fix
// `palace_similarity_coverage.go:76`", the same gap step B recorded as
// "`cohort_archived` is snapshot-wide not cohort-scoped".
//
// W-native; no quarry provenance; this projection has no quarry file at all.
//
// THE FAILURE BEING PROTECTED is a number that is wrong in a direction nobody can
// see. palace-similarity.v1.md's `cohort_archived` is how a consumer tells "an empty
// compatible cohort is an honest incomplete index" from "nothing is similar"; when it
// carried the snapshot-wide archived count it was too large by every archived row
// OUTSIDE the pinned cohort, and every value involved is a plain int whose zero
// already means a real count, so there was nothing on the wire to signal the
// substitution.
//
// The fixture is built so the two counts CANNOT coincide: archived rows exist both
// inside and outside the pinned cohort, so a test that read the wrong field fails.

import (
	"context"
	"log/slog"
	"testing"
)

// archivedCoverageView is a View over a hand-built memory set. It is used instead of a
// real Store because the distinction under test is between two counting passes over
// one snapshot, and a fixture that can place an archived row in a NON-pinned cohort is
// what makes the two numbers differ — which a real embedder would not do on demand.
type archivedCoverageView struct {
	pinned   VectorCohort
	memories []Memory
}

func (v *archivedCoverageView) Database() string { return "main" }
func (v *archivedCoverageView) Generation() Generation {
	return Generation{Database: "main", Sequence: 1, Digest: "d"}
}
func (v *archivedCoverageView) Release()           {}
func (v *archivedCoverageView) MemoryCount() int   { return len(v.memories) }
func (v *archivedCoverageView) MemoryIDs() []int64 { return nil }
func (v *archivedCoverageView) Memory(int64) (Memory, bool) {
	return Memory{}, false
}
func (v *archivedCoverageView) EachMemory(_ context.Context, fn func(Memory) bool) error {
	for _, memory := range v.memories {
		if !fn(memory) {
			return nil
		}
	}
	return nil
}
func (v *archivedCoverageView) EdgeCount() int        { return 0 }
func (v *archivedCoverageView) OutEdges(int64) []Edge { return nil }
func (v *archivedCoverageView) InEdges(int64) []Edge  { return nil }
func (v *archivedCoverageView) EachEdge(_ context.Context, _ func(Edge) bool) error {
	return nil
}
func (v *archivedCoverageView) VectorCohorts(context.Context) ([]VectorCohortStat, error) {
	return nil, nil
}

// EachVector yields only the pinned cohort's rows, with the archived flag — ruling 5's
// shape, which is the whole reason a cohort-scoped archived count is countable at all.
func (v *archivedCoverageView) EachVector(_ context.Context, cohort VectorCohort,
	fn func(int64, []float32, bool) bool) error {
	for _, memory := range v.memories {
		if len(memory.Vector) == 0 || storedVectorCohort(memory) != cohort {
			continue
		}
		if !fn(memory.ID, memory.Vector, memory.IsArchived) {
			return nil
		}
	}
	return nil
}

// archivedCoverageFixture: 5 memories, 3 archived in total. Two of the archived rows
// are in the pinned cohort and one is in another cohort, so snapshot-wide archived (3)
// and cohort-scoped embedded-archived (2) are different numbers.
func archivedCoverageFixture() (*archivedCoverageView, VectorCohort) {
	pinned := VectorCohort{Model: "qwen3", InputScheme: "subject+content", ModelDigest: "sha256:aa", Dimensions: 2}
	other := VectorCohort{Model: "mxbai", InputScheme: "subject+content", ModelDigest: "sha256:bb", Dimensions: 2}
	inCohort := func(id int64, archived bool, cohort VectorCohort) Memory {
		return Memory{ID: id, IsArchived: archived, Vector: []float32{1, 0},
			EmbedModel: cohort.Model, EmbedModelVersion: cohort.InputScheme,
			EmbedModelDigest: cohort.ModelDigest}
	}
	return &archivedCoverageView{pinned: pinned, memories: []Memory{
		inCohort(1, false, pinned),
		inCohort(2, true, pinned),
		inCohort(3, true, pinned),
		inCohort(4, true, other),
		{ID: 5},
	}}, pinned
}

// The two counts are reported separately and neither stands in for the other.
func TestIndexCoverageCountsArchivedInsideThePinnedCohort(t *testing.T) {
	view, pinned := archivedCoverageFixture()
	projection := NewIndexCoverage(slog.New(slog.DiscardHandler))
	projection.SetPinnedCohort(pinned, 7)
	if err := projection.Rebuild(context.Background(), view); err != nil {
		t.Fatal(err)
	}

	projection.mu.Lock()
	counts := projection.states["main"].counts
	projection.mu.Unlock()

	if counts.Embedded != 3 {
		t.Fatalf("embedded = %d, want the 3 pinned-cohort rows", counts.Embedded)
	}
	if counts.Archived != 3 {
		t.Errorf("archived = %d, want the 3 snapshot-wide archived rows", counts.Archived)
	}
	if counts.EmbeddedArchived != 2 {
		t.Fatalf("embedded_archived = %d, want the 2 archived rows INSIDE the pinned cohort "+
			"(snapshot-wide archived is 3, so these are not the same number)", counts.EmbeddedArchived)
	}
}

// The count reaches the wire, which is the half palace-similarity.v1.md's consumer
// reads. A counter that exists and is not threaded through is the same defect.
func TestIndexCoverageReplyCarriesEmbeddedArchived(t *testing.T) {
	view, pinned := archivedCoverageFixture()
	projection := NewIndexCoverage(slog.New(slog.DiscardHandler))
	projection.SetPinnedCohort(pinned, 7)
	if err := projection.Rebuild(context.Background(), view); err != nil {
		t.Fatal(err)
	}
	projection.mu.Lock()
	state := projection.states["main"]
	projection.mu.Unlock()

	reply := projection.reply("main", state, 0)
	if reply.EmbeddedArchived != 2 {
		t.Fatalf("reply.embedded_archived = %d, want 2", reply.EmbeddedArchived)
	}
	if reply.Archived != 3 || reply.Embedded != 3 {
		t.Fatalf("the existing counts changed: archived %d, embedded %d", reply.Archived, reply.Embedded)
	}
}

// With NO pinned cohort the pinned pass does not run, so embedded and
// embedded_archived are both zero — the same state, honestly, rather than a count of
// something that was never scanned. An incomplete cohort could never legitimately
// match a stored vector, which is index_coverage.go's own rule.
func TestEmbeddedArchivedIsZeroWithNoPinnedCohort(t *testing.T) {
	view, _ := archivedCoverageFixture()
	projection := NewIndexCoverage(slog.New(slog.DiscardHandler))
	if err := projection.Rebuild(context.Background(), view); err != nil {
		t.Fatal(err)
	}
	projection.mu.Lock()
	counts := projection.states["main"].counts
	projection.mu.Unlock()
	if counts.Embedded != 0 || counts.EmbeddedArchived != 0 {
		t.Fatalf("with no pinned cohort embedded = %d and embedded_archived = %d, want both 0",
			counts.Embedded, counts.EmbeddedArchived)
	}
	// The snapshot-wide counts still come from the EachMemory pass, which does run.
	if counts.Memories != 5 || counts.Archived != 3 {
		t.Fatalf("the snapshot-wide pass did not run: memories %d, archived %d",
			counts.Memories, counts.Archived)
	}
}
