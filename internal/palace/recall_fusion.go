package palace

// Provenance: ported from gormlin-app internal/palace/fusion_rrf.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-recall.v1.md, stage 5 (rank fusion): "Reciprocal-
// rank fusion with offset 60; a negative offset is normalized to that
// default. Each present arm contributes exactly 1/(k+rank) and a missing arm
// contributes zero. Within an arm the first occurrence of an ID wins. ...
// Raw BM25F scores, cosines, matched fields, anchor kinds and cohort
// identity are retained as per-arm evidence and never participate in
// ordering."
//
// Adaptation at the type seam: candidate identity is the memory ID, not a
// *Memory pointer (contracts/catalog/palace-port-manifest.v1.md); RRF k=60
// is unchanged. FusedCandidate and FusionTrace drop every Memory field;
// DenseVectorSpace becomes VectorCohort, matching recall_dense.go. Dropped:
// RankedAnchorCandidate (a bare alias of AnchorCandidate) and
// FuseRankedCandidates (a bare alias of FuseRRF) — no ported caller uses
// either name, and the seam prefers one spelling per shape.

import "sort"

// RRFK is the literature-default reciprocal-rank-fusion offset. Callers can
// supply a different non-negative offset to FuseRRF when a different rank
// horizon is appropriate.
const RRFK = 60

// AnchorCandidate adapts one exact-anchor hit for rank fusion. AnchorIndex's
// lookup methods return IDs, so callers attach the kind that produced the hit
// while retaining the hit's one-based rank.
type AnchorCandidate struct {
	ID   int64
	Rank int
	Kind AnchorKind
}

// RankAnchorIDs converts the ID-only result of AnchorIndex.Lookup (or one of
// its kind-specific variants) into ranked candidates without changing order.
func RankAnchorIDs(ids []int64, kind AnchorKind) []AnchorCandidate {
	if len(ids) == 0 {
		return nil
	}
	ranked := make([]AnchorCandidate, len(ids))
	for i, id := range ids {
		ranked[i] = AnchorCandidate{ID: id, Rank: i + 1, Kind: kind}
	}
	return ranked
}

// FusionArms contains already-ranked outputs from the three retrieval arms.
// Lexical is the BM25FCandidates output. Anchor is an explicit ranked adapter
// because AnchorIndex returns only IDs. Dense is the report returned by
// DenseCandidates; its Candidates slice is already ranked, with position one
// as rank one.
type FusionArms struct {
	Lexical []BM25FCandidate
	Anchor  []AnchorCandidate
	Dense   DenseCandidateReport
}

// FusionTrace preserves the arm evidence that produced a fused candidate.
// The source candidates are copied before being retained, so their raw
// values are available for diagnostics without becoming inputs to fusion
// ordering.
type FusionTrace struct {
	BM25F  *BM25FCandidate
	Anchor *AnchorCandidate
	Dense  *DenseCandidate

	BM25FRank          int
	BM25FScore         float64
	BM25FMatchedFields []string

	AnchorRank int
	AnchorKind AnchorKind

	DenseRank      int
	DenseRawCosine float64
	DenseCohort    VectorCohort
}

// FusedCandidate is one result ordered by reciprocal-rank fusion.
//
// FusionScore is a rank-fusion artifact, not calibrated relevance. It must
// not be thresholded or compared to a relevance threshold; the sibling
// relevance gate owns that decision. A missing arm contributes zero, and each
// present arm contributes exactly 1/(k+rank).
type FusedCandidate struct {
	ID          int64
	Rank        int
	FusionScore float64
	Trace       *FusionTrace
}

// FuseRRF fuses the three ranked arm outputs using standard reciprocal-rank
// fusion. Omitting k uses RRFK; when supplied, k must be non-negative. A
// negative k is treated as the default so every denominator remains valid.
//
// Only one-based ranks affect FusionScore. Raw BM25F scores, cosine values,
// cohort identity, and anchor kinds are retained in Trace and never
// participate in ordering. The function has no storage or View access and
// does not normalize one candidate against another.
func FuseRRF(arms FusionArms, k ...int) []FusedCandidate {
	offset := RRFK
	if len(k) > 0 {
		offset = k[0]
		if offset < 0 {
			offset = RRFK
		}
	}

	accumulators := make(map[int64]*fusedCandidateAccumulator)
	add := func(id int64, rank int) *fusedCandidateAccumulator {
		if rank <= 0 {
			return nil
		}
		candidate := accumulators[id]
		if candidate == nil {
			candidate = &fusedCandidateAccumulator{ID: id}
			accumulators[id] = candidate
		}
		candidate.FusionScore += 1 / (float64(offset) + float64(rank))
		return candidate
	}

	seenLexical := make(map[int64]struct{}, len(arms.Lexical))
	for i, source := range arms.Lexical {
		id := source.ID
		if _, exists := seenLexical[id]; exists {
			continue
		}
		seenLexical[id] = struct{}{}
		rank := source.Rank
		if rank <= 0 {
			rank = i + 1
		}
		candidate := add(id, rank)
		if candidate == nil {
			continue
		}
		copied := source
		candidate.Trace.BM25F = &copied
		candidate.Trace.BM25FRank = rank
		candidate.Trace.BM25FScore = source.Score
		candidate.Trace.BM25FMatchedFields = append([]string(nil), source.Evidence.MatchedFields...)
	}

	seenAnchor := make(map[int64]struct{}, len(arms.Anchor))
	for i, source := range arms.Anchor {
		if _, exists := seenAnchor[source.ID]; exists {
			continue
		}
		seenAnchor[source.ID] = struct{}{}
		rank := source.Rank
		if rank <= 0 {
			rank = i + 1
		}
		candidate := add(source.ID, rank)
		if candidate == nil {
			continue
		}
		copied := source
		candidate.Trace.Anchor = &copied
		candidate.Trace.AnchorRank = rank
		candidate.Trace.AnchorKind = source.Kind
	}

	seenDense := make(map[int64]struct{}, len(arms.Dense.Candidates))
	for i, source := range arms.Dense.Candidates {
		id := source.ID
		if _, exists := seenDense[id]; exists {
			continue
		}
		seenDense[id] = struct{}{}
		rank := i + 1
		candidate := add(id, rank)
		if candidate == nil {
			continue
		}
		copied := source
		candidate.Trace.Dense = &copied
		candidate.Trace.DenseRank = rank
		candidate.Trace.DenseRawCosine = source.RawCosine
		candidate.Trace.DenseCohort = source.Cohort
	}

	if len(accumulators) == 0 {
		return nil
	}
	results := make([]FusedCandidate, 0, len(accumulators))
	for _, candidate := range accumulators {
		trace := candidate.Trace
		results = append(results, FusedCandidate{
			ID:          candidate.ID,
			FusionScore: candidate.FusionScore,
			Trace:       &trace,
		})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].FusionScore != results[j].FusionScore {
			return results[i].FusionScore > results[j].FusionScore
		}
		return results[i].ID < results[j].ID
	})
	for i := range results {
		results[i].Rank = i + 1
	}
	return results
}

type fusedCandidateAccumulator struct {
	ID          int64
	FusionScore float64
	Trace       FusionTrace
}
