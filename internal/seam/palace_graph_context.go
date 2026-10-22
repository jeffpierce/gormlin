package seam

// palace_graph_context.go — the canonical wire and port for the two read-only
// actions prime's seam ruling 23 adds to the existing palace_graph tool:
// `context` and `expand` (contracts/catalog/palace-port-manifest.v1.md row 303).
//
// W-native; no quarry provenance. Reference only: the quarry called
// BuildGraphContext and its expansion walk directly on a locked *Engine and had
// no wire boundary for either, so nothing here is a port.
//
// contracts/catalog/palace-crosslink.v1.md "Graph context" and "Expansion
// policy, walk and path receipts" are the authority. Ruling 23 amends
// palace-graph-query.v1.md's "one explicit action" rule to "one explicit action
// per call", which is what it meant; these two actions change nothing about
// palace_graph's query, link or unlink actions.
//
// Four rules from that contract are visible in the shapes below, because each
// one is a thing a consumer would otherwise have to guess:
//
//   - The context node cap is 30 PLUS the seed count — the quarry's exact
//     number and the one every consumer including palace-recall.v1.md cites
//     (contradiction 5). NodeCap reports the effective number that call used, so
//     nobody re-derives it.
//   - Truncated is EXACT and is the only answer to whether the result was
//     complete. OmittedNodes is exact only at depth 1 and is otherwise a lower
//     bound that can read zero when nodes were cut, which is why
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
// internal/palace (ruling 8); this is what crosses instead.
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
}

// PalaceGraphContextNode is one node in the expanded neighborhood. Node is the
// canonical identity `<database>/memory/<decimal id>` (ruling 54) and Summary is
// the bounded rendering the mode asked for, never a memory body.
type PalaceGraphContextNode struct {
	MemoryID int64  `json:"memory_id"`
	Node     string `json:"node"`
	Summary  string `json:"summary"`
}

// PalaceGraphContextEdge is one semantic-class row the walk counted. It appears
// only in "full" mode, and one stored row is emitted once per distinct source,
// target and relation type even though it is reachable from both endpoints.
type PalaceGraphContextEdge struct {
	Source       int64   `json:"source"`
	Target       int64   `json:"target"`
	RelationType string  `json:"relation_type"`
	Strength     float64 `json:"strength"`
}

// PalaceGraphContextReply is gormlin.palace.graph.context.v1's reply.
type PalaceGraphContextReply struct {
	Database   string                `json:"database"`
	Generation PalaceGraphGeneration `json:"generation"`
	Mode       string                `json:"mode"`
	Depth      int                   `json:"depth"`
	SeedIDs    []int64               `json:"seed_ids"`
	// NodeCap is the effective cap this call ran under: 30 plus the number of
	// seeds that existed in the snapshot (contradiction 5).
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
	UntrustedData          bool   `json:"untrusted_data"`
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
// omitted: zero taken at a cap boundary is the meaningful case.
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
	LiftRefused   int    `json:"lift_refused"`
	ObservedAt    string `json:"observed_at"`
	UntrustedData bool   `json:"untrusted_data"`
}
