// ported from gormlin-app internal/palace/graph_expansion_types.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. Owned by palace-crosslink
// (manifest resolution 10, rulings R23/C4). NodeRef comes from
// graph_node_ref.go (R41), ClassedSemanticEdge from graph_semantic_edge.go and
// EdgeDirection from types.go (the Store owner declaration, R35 pattern);
// none is redeclared here.
// divergences: none.
package palace

// GraphExpansionHop is one traversal step. From and To describe the
// direction in which the walk moved; Edge retains the authored endpoints.
// RelationType mirrors Edge.RelationType for callers that need the relation
// consulted by the walk policy without reopening the edge.
type GraphExpansionHop struct {
	From         NodeRef             `json:"from"`
	To           NodeRef             `json:"to"`
	RelationType string              `json:"relation_type"`
	Direction    EdgeDirection       `json:"direction"`
	Edge         ClassedSemanticEdge `json:"edge"`
}

// GraphExpansionPath is a complete route from one seed to one reached node.
// Seed is repeated on each returned path so a multi-seed walk can hand a path
// directly to the receipt stage without recovering its origin from hop data.
type GraphExpansionPath struct {
	Seed NodeRef             `json:"seed"`
	Node NodeRef             `json:"node"`
	Path []GraphExpansionHop `json:"path"`
}

// GraphExpansionCapHit records a bounded-walk decision. Candidates is the
// number of walkable candidates at that boundary and Taken is the number that
// crossed that particular cap; zero is meaningful and is never omitted.
type GraphExpansionCapHit struct {
	Kind       string  `json:"kind"`
	At         NodeRef `json:"at"`
	Depth      int     `json:"depth"`
	Candidates int     `json:"candidates"`
	Taken      int     `json:"taken"`
}

const (
	GraphExpansionCapHopBudget   = "hop_budget"
	GraphExpansionCapFanout      = "fanout"
	GraphExpansionCapVisitedNode = "visited_nodes"
)

// GraphExpansionWalk is the detached, deterministic output of a bounded
// graph walk. Nodes is ordered breadth-first with canonical node tie-breaks;
// CapHits is ordered by the same traversal.
type GraphExpansionWalk struct {
	Nodes        []GraphExpansionPath   `json:"nodes"`
	CapHits      []GraphExpansionCapHit `json:"cap_hits"`
	VisitedNodes int                    `json:"visited_nodes"`
}

// GraphWalkPolicy is the admission surface used by WalkSemanticPaths. A
// policy owns relation admission and hop budget; the walker owns neither
// query scoring nor graph relevance.
type GraphWalkPolicy interface {
	Walkable(relation string, direction EdgeDirection) bool
	HopBudget() int
}

// GraphPathAdmissionBasis identifies why a graph neighbor was admitted. It is
// an explanation vocabulary only; the walk and relevance stages own policy.
type GraphPathAdmissionBasis string

const (
	GraphPathAdmissionHardLifecycle           GraphPathAdmissionBasis = "hard_lifecycle"
	GraphPathAdmissionIndependentSoftEvidence GraphPathAdmissionBasis = "independent_soft_evidence"
)

// GraphPathAdmission carries the non-topological evidence for one admitted
// path. Evidence is copied into receipts and never derived from degree,
// fanout, edge strength, or access frequency.
type GraphPathAdmission struct {
	Basis    GraphPathAdmissionBasis `json:"basis"`
	Rule     string                  `json:"rule"`
	Evidence []string                `json:"evidence"`
}

// GraphPathReceiptInput is the public handoff from the walk/admission stages
// to NewGraphPathReceipt. The input contains values only; no store or policy
// reference can be retained by the receipt.
type GraphPathReceiptInput struct {
	Seed      NodeRef             `json:"seed"`
	Hops      []GraphExpansionHop `json:"hops"`
	Decision  string              `json:"decision"`
	Reason    string              `json:"reason"`
	Admission GraphPathAdmission  `json:"admission"`
}
