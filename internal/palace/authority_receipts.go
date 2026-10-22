// ported from gormlin-app internal/palace/authority_receipts.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. The closed authority
// receipt action vocabulary. AuthorityReceipt and newAuthorityReceipt are
// declared once here (contracts/catalog/palace-port-manifest.v1.md,
// palace-authority-maintenance section) and imported by graph_path_receipts.go
// under ruling R45; authorityCloneEdge/authorityCloneEdges live in
// authority_common.go, which ports with this file.
// divergences: none.
package palace

// AuthorityReceiptAction names the authority action described by an
// AuthorityReceipt. Keeping the action vocabulary closed lets every authority
// projection explain itself in one data shape without making the receipt
// itself an authority mechanism.
type AuthorityReceiptAction string

const (
	AuthorityActionSearchExclusion   AuthorityReceiptAction = "search_exclusion"
	AuthorityActionHeadSelection     AuthorityReceiptAction = "head_selection"
	AuthorityActionForkPresentation  AuthorityReceiptAction = "fork_presentation"
	AuthorityActionDuplicateCollapse AuthorityReceiptAction = "duplicate_collapse"
	AuthorityActionAmendmentBundle   AuthorityReceiptAction = "amendment_bundle"
	AuthorityActionConflictBundle    AuthorityReceiptAction = "conflict_bundle"
	AuthorityActionLineageHop        AuthorityReceiptAction = "lineage_hop"
	AuthorityActionWriteFork         AuthorityReceiptAction = "write_fork"
	AuthorityActionGraphExpansion    AuthorityReceiptAction = "graph_expansion"
)

// AuthorityReceipt is the common, data-only explanation for one authority
// action. It is the single receipt vocabulary for this package: the
// amendment, lineage, duplicate, contradiction, fork and write projections
// all return this type rather than a private per-projection receipt struct
// that could drift from the others.
//
// Subject is the node the action is about — the collapse canonical, the fork
// lineage, the write source. It is a pointer because "no single subject" is a
// real state rather than a defaulted one: a contradiction is symmetric, so
// naming either side as its subject would invent a precedence the claim does
// not assert. It is also the only encodable choice, since NodeRef rejects its
// own zero value at the JSON boundary.
//
// Nodes carries the other nodes the action names, such as the absorbed
// duplicates or the ordered fork heads.
//
// Edges contains the complete authored claims involved, each carrying its own
// provenance, evidence, validity and storage class. Provenance and evidence
// are deliberately NOT repeated as receipt-level fields: a second copy is a
// second source of truth, and the leaves that carried one had already begun
// to disagree with the claim beside it.
//
// Documentation note: the future wave-11 policy PoC belongs at the
// reconciliation boundary as a consumer of these receipts. This vocabulary
// intentionally provides no policy interface, no ranking machinery, and no
// behavior that can influence an authority decision. Decision and Reason are
// human-readable strings for an audit stream; nothing in this package
// branches on them.
type AuthorityReceipt struct {
	Action   AuthorityReceiptAction `json:"action"`
	Subject  *NodeRef               `json:"subject,omitempty"`
	Nodes    []NodeRef              `json:"nodes"`
	Decision string                 `json:"decision"`
	Reason   string                 `json:"reason"`
	Edges    []ClassedSemanticEdge  `json:"edges"`
}

// SubjectNode returns the receipt's subject and whether it has one.
func (r AuthorityReceipt) SubjectNode() (NodeRef, bool) {
	if r.Subject == nil {
		return NodeRef{}, false
	}
	return *r.Subject, true
}

// newAuthorityReceipt builds a receipt whose subject and claim set are both
// detached from the caller's input, so a consumer cannot reach back into a
// projection's source rows through the explanation it was handed. A nil
// subject records an action with no single subject.
func newAuthorityReceipt(action AuthorityReceiptAction, subject *NodeRef, decision, reason string, edges []ClassedSemanticEdge) AuthorityReceipt {
	receipt := AuthorityReceipt{
		Action:   action,
		Decision: decision,
		Reason:   reason,
		Edges:    authorityCloneEdges(edges),
	}
	if subject != nil {
		subjectCopy := *subject
		receipt.Subject = &subjectCopy
	}
	return receipt
}
