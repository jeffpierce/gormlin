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
