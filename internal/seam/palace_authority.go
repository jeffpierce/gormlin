package seam

// palace_authority.go — the canonical wire shape for the per-result authority
// conclusion of contracts/catalog/palace-authority-maintenance.v1.md.
//
// W-native file; no quarry provenance header
// (contracts/catalog/palace-port-manifest.v1.md, section 4, last row: "none
// (W-native) | internal/seam/palace_authority.go, internal/seam/palace_maintenance.go").
// Nothing here is a View, a ViewSet or a Generation: internal/palace/projection.go's
// shapes never leave internal/palace (ruling 8), and a conclusion crosses only as
// one of these values. PalaceRecallItem.AuthorityBundle already carries this shape
// as an opaque json.RawMessage so the recall page needs no second decode path; this
// file is its one definition, for the Admin Memory Bank surface, the
// palace_maintenance tool and the later tool face to decode against.
//
// ONE SHAPE CARRIES EVERY AUTHORITY CONCLUSION: intent, heads, amendments,
// conflict bundles, optional lineage, and the ordered receipt stream for every
// action applied. The receipt vocabulary is CLOSED and nothing branches on
// Decision or Reason — they are human-readable strings for an audit stream.
// Provenance is never copied up to receipt level: the complete authored claims
// carry their own provenance, evidence and validity, and a second copy would be a
// second source of truth.

// PalaceAuthorityReceiptAction is the closed receipt action vocabulary. A value
// outside this set is a defect in the producer, never a new action a consumer
// invents.
const (
	PalaceAuthorityActionSearchExclusion   = "search_exclusion"
	PalaceAuthorityActionHeadSelection     = "head_selection"
	PalaceAuthorityActionForkPresentation  = "fork_presentation"
	PalaceAuthorityActionDuplicateCollapse = "duplicate_collapse"
	PalaceAuthorityActionAmendmentBundle   = "amendment_bundle"
	PalaceAuthorityActionConflictBundle    = "conflict_bundle"
	PalaceAuthorityActionLineageHop        = "lineage_hop"
	PalaceAuthorityActionWriteFork         = "write_fork"
	PalaceAuthorityActionGraphExpansion    = "graph_expansion"
)

// PalaceAuthorityIntent is the caller's explicit authority intent. An unset value
// is the unforced default (current); an unrecognized value degrades to current and
// says so, and never quietly hands a caller the historical corpus.
const (
	PalaceAuthorityIntentCurrent    = "current"
	PalaceAuthorityIntentHistorical = "historical"
)

// PalaceAuthorityNode is one graph node reference on the wire: the injective
// <database>/memory/<decimal id> mapping rendered as its three parts, so a
// consumer never parses a joined string.
type PalaceAuthorityNode struct {
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	StableID  string `json:"stable_id"`
}

// PalaceAuthorityProvenance records how an authored claim entered the system.
// Source is operator, agent or migration; Actor is the stored creator verbatim and
// is never inferred.
type PalaceAuthorityProvenance struct {
	Source    string `json:"source"`
	Actor     string `json:"actor"`
	CreatedAt string `json:"created_at"`
}

// PalaceAuthorityClaim is one complete authored claim with its own provenance,
// evidence and validity. ValidUntil is a pointer because an absent optional bound
// is a real state rather than a defaulted one. StoredStrength and Clamped are
// ruling 22's preservation: a stored strength above 1 reads as Confidence 1 and the
// exact stored value is preserved here rather than lost.
type PalaceAuthorityClaim struct {
	From           PalaceAuthorityNode       `json:"from"`
	To             PalaceAuthorityNode       `json:"to"`
	RelationType   string                    `json:"relation_type"`
	Class          int                       `json:"class"`
	Provenance     PalaceAuthorityProvenance `json:"provenance"`
	Confidence     float64                   `json:"confidence"`
	StoredStrength *float64                  `json:"stored_strength,omitempty"`
	Clamped        bool                      `json:"clamped,omitempty"`
	Evidence       []string                  `json:"evidence,omitempty"`
	ValidFrom      string                    `json:"valid_from"`
	ValidUntil     *string                   `json:"valid_until,omitempty"`
	Retracted      bool                      `json:"retracted,omitempty"`
}

// PalaceAuthorityReceipt is the data-only explanation for one authority action.
// Subject is a pointer because "no single subject" is a real state: a symmetric
// contradiction has none, and naming a side would invent a precedence the claim
// does not assert.
type PalaceAuthorityReceipt struct {
	Action   string                 `json:"action"`
	Subject  *PalaceAuthorityNode   `json:"subject,omitempty"`
	Nodes    []PalaceAuthorityNode  `json:"nodes"`
	Decision string                 `json:"decision"`
	Reason   string                 `json:"reason"`
	Edges    []PalaceAuthorityClaim `json:"edges"`
}

// PalaceAuthorityConflict is a neutral presentation of one active contradiction
// claim. Sides is ordered by node identity only, to make the output stable;
// neither position is authoritative.
type PalaceAuthorityConflict struct {
	Sides   [2]PalaceAuthorityNode `json:"sides"`
	Receipt PalaceAuthorityReceipt `json:"receipt"`
}

// PalaceAuthorityLineageHop is one traversal step. From and To are the traversal
// direction; Claim retains the authored direction, so a successor hop can travel
// from an older node to a newer one even though its claim reads newer supersedes
// older.
type PalaceAuthorityLineageHop struct {
	From      PalaceAuthorityNode    `json:"from"`
	To        PalaceAuthorityNode    `json:"to"`
	Direction string                 `json:"direction"`
	Claim     PalaceAuthorityClaim   `json:"claim"`
	Receipt   PalaceAuthorityReceipt `json:"receipt"`
}

// PalaceAuthorityLineageBranch is one complete route away from the origin. Nodes
// and Hops are index-aligned: Nodes[i] is the destination of Hops[i]. A fork stays
// visible as one branch per route, so shared prefixes may occur more than once.
type PalaceAuthorityLineageBranch struct {
	Nodes []PalaceAuthorityNode       `json:"nodes"`
	Hops  []PalaceAuthorityLineageHop `json:"hops"`
}

// PalaceAuthorityLineage is both sides of an origin's supersession history. No
// node-visibility or archive filter is applied, so a predecessor omitted from
// search stays directly reachable in a returned branch.
type PalaceAuthorityLineage struct {
	Origin       PalaceAuthorityNode            `json:"origin"`
	Predecessors []PalaceAuthorityLineageBranch `json:"predecessors"`
	Successors   []PalaceAuthorityLineageBranch `json:"successors"`
}

// PalaceResultAuthority is the one shape carrying every authority conclusion
// attached to a retrieval result. Heads is present only when the result is not its
// own canonical head. Amendments are the source nodes of the active amends claims
// pointing at it; Conflicts are the neutral contradiction bundles naming it;
// neither removes, reorders or adjudicates anything. Lineage is walked only under
// the historical intent. Receipts is the ordered audit stream for every action
// applied, in the order the stage applied them.
type PalaceResultAuthority struct {
	Intent     string                    `json:"intent"`
	Heads      []PalaceAuthorityNode     `json:"heads,omitempty"`
	Amendments []PalaceAuthorityNode     `json:"amendments,omitempty"`
	Conflicts  []PalaceAuthorityConflict `json:"conflicts,omitempty"`
	Lineage    *PalaceAuthorityLineage   `json:"lineage,omitempty"`
	Receipts   []PalaceAuthorityReceipt  `json:"receipts,omitempty"`
}
