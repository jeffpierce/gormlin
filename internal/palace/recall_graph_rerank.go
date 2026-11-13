package palace

// Provenance: ported from the earlier implementation (2026-09-21).
// Recall stage 8: reranking preserves the seed prefix order. The stage is
// additive: it may append packed, receipt-bearing neighbours and may never
// rewrite or reorder the flat-plus-authority prefix. View readers replace
// engine maps; the flat prefix stays unchanged and expansion only appends.
//
// Adaptation at the type seam: none — this file computes over XRankCandidate/
// XRankResult values only, never an Engine or a View, so it ports verbatim.
//
// BLOCKED ON ANOTHER LEAF (report this, do not stub it): NodeRef
// (graph_node_ref.go) and GraphPathReceipt plus cloneGraphPathReceipt
// (graph_path_receipts.go). This file will not compile until that leaf lands
// them.

import (
	"math"
	"sort"
)

// XRankOrigin identifies whether a result came from the flat query seed set
// or from an already-admitted graph expansion.
type XRankOrigin string

const (
	XRankOriginSeed     XRankOrigin = "seed"
	XRankOriginExpanded XRankOrigin = "expanded"
)

// XRankCandidate is the query-dependent evidence for one node. Distance is a
// hop count supplied by the expansion stage; it is not a graph statistic.
// Receipts carry the already-complete path explanations for expanded nodes;
// they are data only and never enter the score.
type XRankCandidate struct {
	Ref        NodeRef            `json:"ref"`
	QueryScore float64            `json:"query_score"`
	Distance   int                `json:"distance,omitempty"`
	Receipts   []GraphPathReceipt `json:"receipts,omitempty"`
}

// XRankBundle is the two-source input to the expanded-result reranker. The
// expansion stage owns admission; this type carries only admitted candidates.
type XRankBundle struct {
	Seeds    []XRankCandidate `json:"seeds"`
	Expanded []XRankCandidate `json:"expanded"`
}

// XRankOptions configures the optional distance cost and output limit.
// DistancePenaltyPerHop is applied as a subtraction, never a multiplier, so
// it cannot improve a negative query score. The maximum defaults to one when
// a positive per-hop cost is requested and MaxDistancePenalty is zero.
type XRankOptions struct {
	Limit                 int     `json:"limit,omitempty"`
	DistancePenaltyPerHop float64 `json:"distance_penalty_per_hop,omitempty"`
	MaxDistancePenalty    float64 `json:"max_distance_penalty,omitempty"`
}

// XRankResult is one deterministically ranked bundle item. Origin remains
// visible after sorting so downstream consumers can distinguish a flat seed
// from an expanded neighbor without reconstructing the input.
type XRankResult struct {
	Ref             NodeRef            `json:"ref"`
	Score           float64            `json:"score"`
	QueryScore      float64            `json:"query_score"`
	Distance        int                `json:"distance,omitempty"`
	DistancePenalty float64            `json:"distance_penalty,omitempty"`
	Origin          XRankOrigin        `json:"origin"`
	Rank            int                `json:"rank"`
	Receipts        []GraphPathReceipt `json:"receipts,omitempty"`
}

const xrankDefaultMaxDistancePenalty = 1.0

// XRankRerankExpandedBundle merges seeds and admitted expanded neighbors.
// Ordering uses only each candidate's own QueryScore and the optional
// demote-only distance cost. There is no set-level normalization or graph
// metadata in the calculation, so adding unrelated graph structure cannot
// change an existing candidate's score or denominator.
func XRankRerankExpandedBundle(bundle XRankBundle, options ...XRankOptions) []XRankResult {
	var opts XRankOptions
	if len(options) > 0 {
		opts = options[0]
	}

	byRef := make(map[NodeRef]xrankScoredCandidate, len(bundle.Seeds)+len(bundle.Expanded))
	add := func(origin XRankOrigin, source XRankCandidate) {
		if math.IsNaN(source.QueryScore) || math.IsInf(source.QueryScore, 0) {
			return
		}
		distance := source.Distance
		if origin == XRankOriginSeed || distance < 0 {
			distance = 0
		}
		penalty := xrankDistancePenalty(distance, opts)
		candidate := xrankScoredCandidate{
			Ref:             source.Ref,
			QueryScore:      source.QueryScore,
			Distance:        distance,
			DistancePenalty: penalty,
			Score:           source.QueryScore - penalty,
			Origin:          origin,
			Receipts:        cloneGraphPathReceipts(source.Receipts),
		}
		if current, exists := byRef[source.Ref]; !exists || xrankCandidateBetter(candidate, current) {
			byRef[source.Ref] = candidate
		}
	}

	for _, source := range bundle.Seeds {
		add(XRankOriginSeed, source)
	}
	for _, source := range bundle.Expanded {
		add(XRankOriginExpanded, source)
	}

	results := make([]XRankResult, 0, len(byRef))
	for _, candidate := range byRef {
		results = append(results, XRankResult{
			Ref:             candidate.Ref,
			Score:           candidate.Score,
			QueryScore:      candidate.QueryScore,
			Distance:        candidate.Distance,
			DistancePenalty: candidate.DistancePenalty,
			Origin:          candidate.Origin,
			Receipts:        cloneGraphPathReceipts(candidate.Receipts),
		})
	}
	sort.Slice(results, func(i, j int) bool { return xrankResultLess(results[i], results[j]) })
	if opts.Limit > 0 && len(results) > opts.Limit {
		results = results[:opts.Limit]
	}
	for i := range results {
		results[i].Rank = i + 1
	}
	return results
}

type xrankScoredCandidate struct {
	Ref             NodeRef
	QueryScore      float64
	Distance        int
	DistancePenalty float64
	Score           float64
	Origin          XRankOrigin
	Receipts        []GraphPathReceipt
}

func xrankDistancePenalty(distance int, opts XRankOptions) float64 {
	if distance <= 0 || opts.DistancePenaltyPerHop <= 0 ||
		math.IsNaN(opts.DistancePenaltyPerHop) || math.IsInf(opts.DistancePenaltyPerHop, 0) {
		return 0
	}
	maxPenalty := opts.MaxDistancePenalty
	if maxPenalty <= 0 || math.IsNaN(maxPenalty) || math.IsInf(maxPenalty, 0) {
		maxPenalty = xrankDefaultMaxDistancePenalty
	}
	penalty := float64(distance) * opts.DistancePenaltyPerHop
	if math.IsInf(penalty, 0) || penalty > maxPenalty {
		return maxPenalty
	}
	return penalty
}

func xrankCandidateBetter(left, right xrankScoredCandidate) bool {
	if left.Score != right.Score {
		return left.Score > right.Score
	}
	if left.QueryScore != right.QueryScore {
		return left.QueryScore > right.QueryScore
	}
	if left.DistancePenalty != right.DistancePenalty {
		return left.DistancePenalty < right.DistancePenalty
	}
	if left.Distance != right.Distance {
		return left.Distance < right.Distance
	}
	return false
}

func xrankResultLess(left, right XRankResult) bool {
	if left.Score != right.Score {
		return left.Score > right.Score
	}
	if left.Ref.String() != right.Ref.String() {
		return left.Ref.String() < right.Ref.String()
	}
	if left.Ref.Namespace != right.Ref.Namespace {
		return left.Ref.Namespace < right.Ref.Namespace
	}
	if left.Ref.Kind != right.Ref.Kind {
		return left.Ref.Kind < right.Ref.Kind
	}
	if left.Ref.StableID != right.Ref.StableID {
		return left.Ref.StableID < right.Ref.StableID
	}
	if left.QueryScore != right.QueryScore {
		return left.QueryScore > right.QueryScore
	}
	if left.DistancePenalty != right.DistancePenalty {
		return left.DistancePenalty < right.DistancePenalty
	}
	if left.Distance != right.Distance {
		return left.Distance < right.Distance
	}
	return false
}
