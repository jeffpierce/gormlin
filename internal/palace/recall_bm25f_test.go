package palace

// Provenance: ported from gormlin-app internal/palace/bm25f_test.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Same header
// as recall_bm25f.go. Adaptation: memories move from map[int64]*Memory to
// map[int64]Memory (a stage-2 pool), and candidate assertions read ID
// instead of Memory.ID; ranking, evidence and IDF assertions are unchanged.

import (
	"math"
	"testing"
)

func TestBM25FCandidatesRankAndEvidence(t *testing.T) {
	pool := map[int64]Memory{
		1: {ID: 1, Subject: "rare anchor", Content: "short note"},
		2: {ID: 2, Subject: "other", Content: "rare anchor"},
		3: {ID: 3, Subject: "unrelated", Content: "filler"},
	}
	stats := NewFieldStats()
	stats.Rebuild([]Memory{pool[1], pool[2], pool[3]})

	got := BM25FCandidates(stats, pool, "rare anchor", 0)
	if len(got) != 2 {
		t.Fatalf("candidate count = %d, want 2", len(got))
	}
	if got[0].ID != 1 || got[1].ID != 2 {
		t.Fatalf("candidate order = %d, %d, want 1, 2", got[0].ID, got[1].ID)
	}
	if got[0].Rank != 1 || got[1].Rank != 2 {
		t.Fatalf("ranks = %d, %d, want 1, 2", got[0].Rank, got[1].Rank)
	}

	first := got[0].Evidence
	if len(first.MatchedFields) != 1 || first.MatchedFields[0] != FieldSubject {
		t.Fatalf("matched fields = %v, want [%s]", first.MatchedFields, FieldSubject)
	}
	if gotTerms := first.Fields[FieldSubject].Terms; len(gotTerms) != 2 || gotTerms[0] != "rare" || gotTerms[1] != "anchor" {
		t.Errorf("subject terms = %v, want [rare anchor]", gotTerms)
	}
	second := got[1].Evidence
	if len(second.MatchedFields) != 1 || second.MatchedFields[0] != FieldContent {
		t.Fatalf("second matched fields = %v, want [%s]", second.MatchedFields, FieldContent)
	}
	if first.Fields[FieldSubject].Contribution <= second.Fields[FieldContent].Contribution {
		t.Errorf("subject contribution = %v, content contribution = %v; subject weight should win", first.Fields[FieldSubject].Contribution, second.Fields[FieldContent].Contribution)
	}
	if math.Abs(got[0].Score-first.Fields[FieldSubject].Contribution) > 1e-12 {
		t.Errorf("score = %v, want sum of field contributions", got[0].Score)
	}
}

func TestBM25FUsesIDFAndLengthNormalization(t *testing.T) {
	pool := map[int64]Memory{
		1: {ID: 1, Content: "rare"},
		2: {ID: 2, Content: "common"},
		3: {ID: 3, Content: "common filler filler filler filler"},
	}
	stats := NewFieldStats()
	stats.Rebuild([]Memory{pool[1], pool[2], pool[3]})

	got := BM25FCandidates(stats, pool, "rare common", 0)
	if len(got) != 3 {
		t.Fatalf("candidate count = %d, want 3", len(got))
	}
	if got[0].ID != 1 {
		t.Fatalf("rare-term candidate rank = %d, want 1", got[0].ID)
	}
	if got[0].Score <= got[1].Score {
		t.Errorf("rare-term score = %v, common-term score = %v; rare IDF should be larger", got[0].Score, got[1].Score)
	}
	if got[1].ID != 2 || got[1].Score <= got[2].Score {
		t.Errorf("length-normalization order = (%d, %v), (%d, %v); short common document should beat verbose one", got[1].ID, got[1].Score, got[2].ID, got[2].Score)
	}
}

func TestBM25FScoreIsNotLocalBestNormalized(t *testing.T) {
	pool := map[int64]Memory{
		1: {ID: 1, Subject: "incident"},
		2: {ID: 2, Subject: "other"},
	}
	stats := NewFieldStats()
	stats.Rebuild([]Memory{pool[1], pool[2]})

	got := BM25FCandidates(stats, pool, "incident", 0)
	if len(got) != 1 {
		t.Fatalf("candidate count = %d, want 1", len(got))
	}
	if got[0].Score <= 1 {
		t.Fatalf("raw score = %v, want a value above 1; local-best normalization would force it to 1", got[0].Score)
	}
	if got[0].Score == 1 {
		t.Fatal("BM25F score was normalized by the local best candidate")
	}
}

// TestBM25FCandidatesExcludesOutOfPoolDocuments proves the seam adaptation:
// a document present in FieldStats but not in the caller's pool (already
// excluded by stage 2 — archive, authority, or other pool-predicate rules)
// never produces a candidate.
func TestBM25FCandidatesExcludesOutOfPoolDocuments(t *testing.T) {
	all := []Memory{
		{ID: 1, Subject: "incident report"},
		{ID: 2, Subject: "incident report"},
	}
	stats := NewFieldStats()
	stats.Rebuild(all)

	pool := map[int64]Memory{1: all[0]} // memory 2 excluded from the pool
	got := BM25FCandidates(stats, pool, "incident", 0)
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("candidates = %+v, want only pool member 1", got)
	}
}
