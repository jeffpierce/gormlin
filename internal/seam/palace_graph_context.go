package seam

// palace_graph_context.go — the canonical wire and port for the two read-only
// actions added to the existing palace_graph tool:
// `context` and `expand`.
//
// Gormlin-native; nothing ported. Reference only: the earlier code called
// BuildGraphContext and its expansion walk directly on a locked *Engine and had
// no wire boundary for either, so nothing here is a port.
//
// The graph query's "one explicit action" rule means one explicit action
// per call; these two actions change nothing about
// palace_graph's query, link or unlink actions.
//
// Four rules are visible in the shapes below, because each
// one is a thing a consumer would otherwise have to guess:
//
//   - The context node cap is 30 PLUS the seed count — the earlier implementation's exact
//     number and the one every consumer, including recall, cites.
//     NodeCap reports the effective number that call used, so
//     nobody re-derives it.
//   - Truncated is EXACT and is the only answer to whether the result was
//     complete. OmittedNodes is nonzero exactly when Truncated is true and is
//     exact at depth 1; at depth 2 a node cut short of the last level is not
//     expanded, so it is a lower bound, which is why
//     OmittedNodesLowerBound travels beside it instead of a footnote.
//   - Every expansion decision carries a reason code AND a nonempty reason, and
//     both directions of every first-set relation are enumerable, so an audit
//     sees rejections and not only traversals.
//   - Every cap hit records its kind, node, depth, candidate count and taken
//     count; a zero taken count is meaningful and is never omitted, so Taken is
//     not an omitempty field.
//
// Strict decoding (unknown and trailing fields rejected) is the bridge and tool
// decoder's job at the boundary that reads these shapes.

import "context"

// PalaceGraphContextService is the read-only graph-context and graph-expansion
// surface. Both calls acquire a View, compute with no lock held, copy what they
// return and release; neither retains derived state and neither bumps access
// tracking.
type PalaceGraphContextService interface {
	GraphContext(context.Context, PalaceGraphContextQuery) (PalaceGraphContextReply, error)
	ExpandGraph(context.Context, PalaceGraphExpandQuery) (PalaceGraphExpandReply, error)
}

// PalaceGraphGeneration is the seam-safe provenance triple for one database's
// published state — {database, digest, sequence} plus the snapshot's own graph
// revision. A View, a ViewSet and a Generation never cross out of
// internal/palace; this is what crosses instead.
type PalaceGraphGeneration struct {
	Database      string `json:"database"`
	Sequence      uint64 `json:"sequence"`
	Digest        string `json:"digest"`
	GraphRevision uint64 `json:"graph_revision"`
}

// PalaceGraphContextQuery is gormlin.palace.graph.context.v1's request. Depth 0
// means the default of 1; Mode "" means "summary".
type PalaceGraphContextQuery struct {
	Database string  `json:"database"`
	SeedIDs  []int64 `json:"seed_ids"`
	Depth    int     `json:"depth"`
	Mode     string  `json:"mode"`
	// Intent is "current" (the default) or "historical". Under current an
	// archived memory is never a node, never takes the cap and is never walked
	// through; under historical it is returned with IsArchived set (Jeff
	// 2026-12-01 14:00 PT, "Hide on current").
	Intent string `json:"intent,omitempty"`
}

// PalaceGraphContextNode is one node in the expanded neighborhood. Node is the
// canonical identity `<database>/memory/<decimal id>` and Summary is
// the bounded rendering the mode asked for, never a memory body.
type PalaceGraphContextNode struct {
	MemoryID   int64  `json:"memory_id"`
	Node       string `json:"node"`
	Summary    string `json:"summary"`
	IsArchived bool   `json:"is_archived"`
}

// PalaceGraphContextEdge is one edge the walk counted: a stored row of any
// class, or a derived similarity neighbor (Derived true, relation "similar",
// class "similarity", strength = cosine). It appears only in "full" mode, once
// per distinct source, target, relation type and class.
type PalaceGraphContextEdge struct {
	Source       int64   `json:"source"`
	Target       int64   `json:"target"`
	RelationType string  `json:"relation_type"`
	Strength     float64 `json:"strength"`
	Class        string  `json:"class"`
	Derived      bool    `json:"derived"`
}

// PalaceGraphContextReply is gormlin.palace.graph.context.v1's reply.
type PalaceGraphContextReply struct {
	Database   string                `json:"database"`
	Generation PalaceGraphGeneration `json:"generation"`
	Mode       string                `json:"mode"`
	Depth      int                   `json:"depth"`
	SeedIDs    []int64               `json:"seed_ids"`
	// NodeCap is the effective cap this call ran under: 30 plus the number of
	// requested seeds.
	NodeCap    int                      `json:"node_cap"`
	Nodes      []PalaceGraphContextNode `json:"nodes"`
	Edges      []PalaceGraphContextEdge `json:"edges"`
	TotalEdges int                      `json:"total_edges"`
	Truncated  bool                     `json:"truncated"`
	// OmittedNodes is exact only at depth 1. OmittedNodesLowerBound is true
	// whenever it is a lower bound, so no surface presents it as a total.
	OmittedNodes           int    `json:"omitted_nodes"`
	OmittedNodesLowerBound bool   `json:"omitted_nodes_lower_bound"`
	ObservedAt             string `json:"observed_at"`
	// EdgeClassCounts counts the traversed edges per class name; derived
	// similar edges count under "derived_similarity". SimilarityState is
	// "ready" when derived edges were traversed, else the cause they were not,
	// or "vector_pending" when a live seed has no usable vector yet
	// (SimilarityPendingSeeds names them).
	EdgeClassCounts        map[string]int `json:"edge_class_counts"`
	SimilarityState        string         `json:"similarity_state"`
	SimilarityPendingSeeds []int64        `json:"similarity_pending_seeds,omitempty"`
	// SimilarityBuild: see PalaceGraphPage.SimilarityBuild.
	SimilarityBuild *PalaceSimilarityDegradation `json:"similarity_build,omitempty"`
	// SkippedArchived counts edges left out because their far end is archived
	// and the walk was scoped to active memories (recall archive=active).
	SkippedArchived int `json:"skipped_archived,omitempty"`
}

// PalaceGraphExpandQuery is gormlin.palace.graph.expand.v1's request. Intent is
// "current" (the default) or "historical"; an unrecognized intent yields a zero
// hop budget and fails closed rather than being normalized. FanoutCap and
// VisitedNodeCap are explicit and non-negative — a zero cap is valid and takes
// nothing, a negative cap is ERR-PROTOCOL-UNQUALIFIED.
type PalaceGraphExpandQuery struct {
	Database       string  `json:"database"`
	SeedIDs        []int64 `json:"seed_ids"`
	Intent         string  `json:"intent"`
	FanoutCap      *int    `json:"fanout_cap"`
	VisitedNodeCap *int    `json:"visited_node_cap"`
}

// PalaceGraphExpandHop is one traversal step. From and To describe the direction
// the walk moved in; Source and Target keep the row's authored endpoints, so a
// hop taken against an edge's authored direction is still auditable.
type PalaceGraphExpandHop struct {
	From         string  `json:"from"`
	To           string  `json:"to"`
	Source       string  `json:"source"`
	Target       string  `json:"target"`
	RelationType string  `json:"relation_type"`
	Direction    string  `json:"direction"`
	Class        int     `json:"class"`
	ClassName    string  `json:"class_name"`
	Confidence   float64 `json:"confidence"`
	ValidFrom    string  `json:"valid_from"`
}

// PalaceGraphExpandPath is one admitted neighbor with the complete chain from
// seed to subject. ReceiptComplete is the path-receipt stage's own verdict: a
// receipt that cannot account for every hop refuses, and a path whose receipt
// refused is reported with its cause rather than presented as admitted.
type PalaceGraphExpandPath struct {
	Seed            string                 `json:"seed"`
	Node            string                 `json:"node"`
	Hops            []PalaceGraphExpandHop `json:"hops"`
	Decision        string                 `json:"decision"`
	Reason          string                 `json:"reason"`
	AdmissionBasis  string                 `json:"admission_basis"`
	AdmissionRule   string                 `json:"admission_rule"`
	Evidence        []string               `json:"evidence"`
	ReceiptComplete bool                   `json:"receipt_complete"`
	ReceiptCause    string                 `json:"receipt_cause,omitempty"`
}

// PalaceGraphExpandCapHit records one bounded-walk decision. Taken is never
// omitted: zero taken at a cap boundary is the meaningful case. Depth -1
// denotes the seed-set boundary; At is the first seed omitted there.
type PalaceGraphExpandCapHit struct {
	Kind       string `json:"kind"`
	At         string `json:"at"`
	Depth      int    `json:"depth"`
	Candidates int    `json:"candidates"`
	Taken      int    `json:"taken"`
}

// PalaceGraphExpandDecision is one relation/direction admission decision. Every
// first-set relation is enumerated in both directions whether or not the walk
// reached it, so an audit sees the rejections.
type PalaceGraphExpandDecision struct {
	RelationType   string `json:"relation_type"`
	Direction      string `json:"direction"`
	Intent         string `json:"intent"`
	Classification string `json:"classification,omitempty"`
	Walkable       bool   `json:"walkable"`
	HopBudget      int    `json:"hop_budget"`
	ReasonCode     string `json:"reason_code"`
	Reason         string `json:"reason"`
}

// PalaceGraphExpandReply is gormlin.palace.graph.expand.v1's reply.
type PalaceGraphExpandReply struct {
	Database       string                      `json:"database"`
	Generation     PalaceGraphGeneration       `json:"generation"`
	Intent         string                      `json:"intent"`
	HopBudget      int                         `json:"hop_budget"`
	FanoutCap      int                         `json:"fanout_cap"`
	VisitedNodeCap int                         `json:"visited_node_cap"`
	SeedIDs        []int64                     `json:"seed_ids"`
	Paths          []PalaceGraphExpandPath     `json:"paths"`
	CapHits        []PalaceGraphExpandCapHit   `json:"cap_hits"`
	Decisions      []PalaceGraphExpandDecision `json:"decisions"`
	VisitedNodes   int                         `json:"visited_nodes"`
	// LiftRefused counts stored rows the type seam refused to lift (a zero
	// creation time, a non-finite or negative strength, an unliftable
	// endpoint). They are reported, never silently skipped.
	LiftRefused int    `json:"lift_refused"`
	ObservedAt  string `json:"observed_at"`
	// EdgeClassCounts counts the edges offered to the walk per class name
	// (stored rows by class, derived similar edges as "derived_similarity");
	// SimilarityState is "ready" or the cause derived edges were absent.
	EdgeClassCounts map[string]int `json:"edge_class_counts"`
	SimilarityState string         `json:"similarity_state"`
	// SimilarityBuild: see PalaceGraphPage.SimilarityBuild.
	SimilarityBuild *PalaceSimilarityDegradation `json:"similarity_build,omitempty"`
	// SkippedArchived counts stored rows left out of the walk because an end is
	// archived and the intent is current.
	SkippedArchived int `json:"skipped_archived,omitempty"`
}
