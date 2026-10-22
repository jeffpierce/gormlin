package palace

// Provenance: ported from gormlin-app internal/palace/degraded_mode_test.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Same
// header as recall_degraded.go. Adaptation: Memories moves from
// map[int64]*Memory to a []Memory / map[int64]Memory pool.
//
// Not ported: degraded_contract_test.go. Its cases drive Engine.Recall,
// Engine.RecallSingle and Engine.DenseCandidates end to end against a quarry
// Engine — the assembled single-database pipeline that recall_pipeline.go /
// recall_single.go / recall_pool.go compose (contracts/catalog/
// palace-port-manifest.v1.md), which is outside this leaf's file set (the
// top-level orchestration the join writes). The individual-stage assertions
// those cases make about honest lexical relevance and fail-closed behavior
// with no query vector are covered here and in recall_gate_test.go /
// recall_bm25f_test.go against the ported stage functions directly.

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestRunDegradedRetrievalUsesOnlyRelevanceArms(t *testing.T) {
	pool := map[int64]Memory{
		1: {ID: 1, Subject: "incident gormlin:7", Content: "embedding outage", AccessCount: 1},
		2: {ID: 2, Subject: "incident gormlin:7", Content: "embedding outage", Foundational: true, AccessCount: 10000},
		3: {ID: 3, Subject: "unrelated memory", Foundational: true, AccessCount: 100000},
	}
	ordered := []Memory{pool[1], pool[2], pool[3]}
	stats := NewFieldStats()
	stats.Rebuild(ordered)
	anchors := NewAnchorIndex()
	anchors.Rebuild(ordered)

	got := RunDegradedRetrieval(DegradedRetrievalInput{
		Stats:       stats,
		AnchorIndex: anchors,
		Pool:        pool,
		Query:       "incident gormlin:7",
		Limit:       0,
	})

	if got.Degradation.Mode != RetrievalModeDegradedNoEmbedding {
		t.Fatalf("degradation mode = %q, want %q", got.Degradation.Mode, RetrievalModeDegradedNoEmbedding)
	}
	if want := []string{RetrievalArmBM25F, RetrievalArmExactAnchor}; !reflect.DeepEqual(got.Degradation.Arms, want) {
		t.Fatalf("degradation arms = %v, want %v", got.Degradation.Arms, want)
	}
	if len(got.BM25F) != 2 {
		t.Fatalf("BM25F candidate count = %d, want 2", len(got.BM25F))
	}
	for _, candidate := range got.BM25F {
		if candidate.ID == 3 {
			t.Fatal("unrelated foundational memory entered BM25F candidates")
		}
	}
	if !reflect.DeepEqual(got.ExactAnchorIDs, []int64{1, 2}) {
		t.Fatalf("exact-anchor IDs = %v, want [1 2]", got.ExactAnchorIDs)
	}
}

func TestDegradedRetrievalMarkerSurvivesJSONSerialization(t *testing.T) {
	got := RunDegradedRetrieval(DegradedRetrievalInput{
		Stats:       NewFieldStats(),
		AnchorIndex: NewAnchorIndex(),
		Pool:        map[int64]Memory{},
		Query:       "ordinary prose",
	})

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal degraded result: %v", err)
	}
	var decoded DegradedRetrievalResult
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal degraded result: %v", err)
	}
	if !reflect.DeepEqual(decoded.Degradation, got.Degradation) {
		t.Fatalf("degradation marker changed across JSON: got=%+v want=%+v", decoded.Degradation, got.Degradation)
	}
	if !reflect.DeepEqual(decoded.Degradation.Arms, []string{RetrievalArmBM25F, RetrievalArmExactAnchor}) {
		t.Fatalf("decoded arms = %v, want both relevance arms", decoded.Degradation.Arms)
	}

	var wire struct {
		Degradation DegradationMarker `json:"degradation"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatalf("unmarshal wire marker: %v", err)
	}
	if wire.Degradation.Mode != "degraded_no_embedding" {
		t.Fatalf("wire mode = %q, want degraded_no_embedding", wire.Degradation.Mode)
	}
}

func TestRunDegradedRetrievalReportsOnlyArmsThatRan(t *testing.T) {
	got := RunDegradedRetrieval(DegradedRetrievalInput{
		AnchorIndex: NewAnchorIndex(),
		Pool:        map[int64]Memory{},
		Query:       "ordinary prose",
	})

	if !reflect.DeepEqual(got.Degradation.Arms, []string{RetrievalArmExactAnchor}) {
		t.Fatalf("degradation arms = %v, want only %q", got.Degradation.Arms, RetrievalArmExactAnchor)
	}
	if got.BM25F != nil {
		t.Fatalf("BM25F candidates = %#v, want nil when stats arm did not run", got.BM25F)
	}
}

func TestRunEmptyCohortRetrievalReportsDistinctMode(t *testing.T) {
	pool := map[int64]Memory{1: {ID: 1, Subject: "incident", Content: "outage"}}
	stats := NewFieldStats()
	stats.Rebuild([]Memory{pool[1]})

	got := RunEmptyCohortRetrieval(DegradedRetrievalInput{Stats: stats, Pool: pool, Query: "incident"})
	if got.Degradation.Mode != RetrievalModeDegradedEmptyCohort {
		t.Fatalf("mode = %q, want %q", got.Degradation.Mode, RetrievalModeDegradedEmptyCohort)
	}
	if got.Degradation.Mode == RetrievalModeDegradedNoEmbedding {
		t.Fatal("empty-cohort degradation must not be reported as no-embedding")
	}
}

func TestRunDegradedRetrievalExactAnchorRespectsPool(t *testing.T) {
	anchors := NewAnchorIndex()
	anchors.Rebuild([]Memory{
		{ID: 1, Content: "TIX-9001"},
		{ID: 2, Content: "TIX-9001"},
	})
	// Memory 2 is excluded from the pool by stage 2 (e.g. archived).
	pool := map[int64]Memory{1: {ID: 1, Content: "TIX-9001"}}

	got := RunDegradedRetrieval(DegradedRetrievalInput{AnchorIndex: anchors, Pool: pool, Query: "TIX-9001"})
	if !reflect.DeepEqual(got.ExactAnchorIDs, []int64{1}) {
		t.Fatalf("exact-anchor IDs = %v, want [1] (pool-excluded memory must not surface)", got.ExactAnchorIDs)
	}
}
