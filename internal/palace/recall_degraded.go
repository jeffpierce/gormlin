package palace

// Provenance: ported from gormlin-app internal/palace/degraded_mode.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-recall.v1.md: "Degraded mode is part of the
// contract, not an error path. With no query vector the dense arm cannot
// run; fusion and the gate still run over the lexical and exact-anchor
// arms, and the page carries mode degraded_no_embedding with arms bm25f and
// exact_anchor. A vector-less recall fails closed rather than returning
// low-confidence guesses."
// contracts/catalog/palace-port-manifest.v1.md: "adds the cohort-empty
// degradation alongside degraded_no_embedding."
//
// Adaptation at the type seam: Memories moves from map[int64]*Memory to
// map[int64]Memory (the stage-2 pool); BM25FCandidates and AnchorIndex are
// this leaf's own ported functions, unchanged in call shape. Added:
// RetrievalModeDegradedEmptyCohort and DegradedCohortEmpty, the
// cohort-empty degradation the manifest asks for — an out-of-cohort dense
// scan (every stored vector incompatible with the caller's pinned profile)
// is a distinct, honest degradation from "no query vector at all", and the
// contract requires "an empty compatible cohort is an honest incomplete
// index, never proof that no relevant memory exists." Both markers share one
// shape so a caller renders either without a type switch.

// RetrievalModeDegradedNoEmbedding identifies a query-level retrieval
// degradation. It is deliberately distinct from an ordinary keyword search:
// the caller supplied a query for semantic recall, but embedding that query
// failed (or no query vector was supplied at all).
const RetrievalModeDegradedNoEmbedding = "degraded_no_embedding"

// RetrievalModeDegradedEmptyCohort identifies a query-level retrieval
// degradation where a query vector exists but the caller's pinned cohort has
// no compatible stored vectors: every candidate the dense arm could have
// scored is out of cohort. This is reported from View.VectorCohorts, never
// invented here.
const RetrievalModeDegradedEmptyCohort = "degraded_empty_cohort"

// These are the only relevance arms available when a query vector does not
// exist. Keep the wire values stable: MCP, bridge, and frontend consumers can
// render them without depending on Go type names.
const (
	RetrievalArmBM25F       = "bm25f"
	RetrievalArmExactAnchor = "exact_anchor"
)

// DegradationMarker is caller-visible retrieval state. Logging an embedding
// failure is diagnostic only; it cannot tell an MCP, bridge, or frontend
// caller that the returned result set is degraded. This marker is part of the
// returned value and has explicit JSON fields so it survives wire
// serialization.
type DegradationMarker struct {
	Mode string   `json:"mode"`
	Arms []string `json:"arms"`
}

// DegradedRetrievalInput supplies the already-available corpus artifacts to
// the query-level degraded path. The caller owns their lifecycle; this
// function does not mutate the pool or either index.
//
// A nil Stats or AnchorIndex means that arm did not run and is omitted from
// the marker. In the normal degraded path both artifacts should be supplied,
// so the marker reports both honest relevance arms even when one returns no
// candidates.
type DegradedRetrievalInput struct {
	Stats       *FieldStats
	AnchorIndex *AnchorIndex
	Pool        map[int64]Memory
	Query       string
	Limit       int
}

// DegradedRetrievalResult contains the separate relevance candidates used by
// a query-level no-embedding recall. BM25F carries raw lexical scores and
// evidence. ExactAnchorIDs carries membership IDs because AnchorIndex is an
// exact-membership arm and intentionally does not invent a score.
//
// The arms remain separate so a later rank-fusion step can combine them
// without pretending that BM25F scores and exact-anchor membership share a
// numeric scale. No foundational status, access count, centrality, or other
// non-relevance signal is consulted here.
type DegradedRetrievalResult struct {
	BM25F          []BM25FCandidate  `json:"bm25f"`
	ExactAnchorIDs []int64           `json:"exact_anchor_ids"`
	Degradation    DegradationMarker `json:"degradation"`
}

// RunDegradedRetrieval executes only the honest relevance arms available
// without a usable query vector: BM25F lexical retrieval and exact-anchor
// lookup. A positive limit caps each arm; a non-positive limit follows the
// candidate APIs' convention and returns all candidates.
//
// This is a query-level failure path. Missing vectors on individual records
// in a healthy vector query are a separate dense-arm exclusion concern
// (recall_dense.go) and are not represented here.
func RunDegradedRetrieval(input DegradedRetrievalInput) DegradedRetrievalResult {
	return runDegradedRetrieval(RetrievalModeDegradedNoEmbedding, input)
}

// RunEmptyCohortRetrieval is the cohort-empty counterpart: a query vector
// exists, but the caller's pinned cohort has no compatible stored vectors, so
// the dense arm can run and would honestly find nothing. The relevance arms
// available are identical to the no-embedding path; only the reported mode
// differs, so a caller (or an operator reading logs) never confuses "we
// could not embed the query" with "the index has nothing in this cohort yet".
func RunEmptyCohortRetrieval(input DegradedRetrievalInput) DegradedRetrievalResult {
	return runDegradedRetrieval(RetrievalModeDegradedEmptyCohort, input)
}

func runDegradedRetrieval(mode string, input DegradedRetrievalInput) DegradedRetrievalResult {
	result := DegradedRetrievalResult{
		Degradation: DegradationMarker{
			Mode: mode,
			Arms: make([]string, 0, 2),
		},
	}

	if input.Stats != nil {
		result.Degradation.Arms = append(result.Degradation.Arms, RetrievalArmBM25F)
		result.BM25F = BM25FCandidates(input.Stats, input.Pool, input.Query, input.Limit)
	}

	if input.AnchorIndex != nil {
		result.Degradation.Arms = append(result.Degradation.Arms, RetrievalArmExactAnchor)
		ids := input.AnchorIndex.LookupText(input.Query)
		for _, id := range ids {
			if _, exists := input.Pool[id]; !exists {
				continue
			}
			result.ExactAnchorIDs = append(result.ExactAnchorIDs, id)
			if input.Limit > 0 && len(result.ExactAnchorIDs) == input.Limit {
				break
			}
		}
	}

	return result
}
