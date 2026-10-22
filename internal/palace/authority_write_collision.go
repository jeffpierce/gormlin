// ported from gormlin-app internal/palace/authority_write_collision.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim, TYPES ONLY (contradiction 2, ruling 33).
// This owner declares the write-fork receipt vocabulary; EMITTING it on the graph
// write path stays with contracts/catalog/palace-graph-mutation.v1.md, and v1
// only reports the fork condition through the maintenance audit
// (maintenance_audit.go's write-fork findings), which is why nothing in this
// file has a W writer yet. AuthorityActionWriteFork is authority_receipts.go's
// constant, not redeclared here.
// divergences: none.
// Test not carried: authority_write_collision_test.go asserts through the quarry
// SemanticEdgeStore.WriteWithResult, which does not port (there is no second
// writer in W — the Store owns every byte) — not carried, covered by
// maintenance_audit.go's write-fork finding assertions in
// maintenance_audit_test.go, which exercise this vocabulary at value level
// through the only v1 producer of it. Never deleted from the quarry.
package palace

// SemanticWriteStatus summarizes the committed outcome of a detailed
// semantic write. A duplicate-only batch is an already-claimed success; it
// is not an error that a caller should retry.
type SemanticWriteStatus string

const (
	SemanticWriteStatusCommitted      SemanticWriteStatus = "committed"
	SemanticWriteStatusAlreadyClaimed SemanticWriteStatus = "already_claimed"
)

// SemanticWriteNoticeKind identifies non-error feedback emitted by a write.
type SemanticWriteNoticeKind string

const SemanticWriteNoticeForkCreated SemanticWriteNoticeKind = "fork_created"

// SemanticWriteNotice reports a write-time event that callers may surface to
// an operator or an audit stream. Notices do not invalidate the write.
type SemanticWriteNotice struct {
	Kind   SemanticWriteNoticeKind `json:"kind"`
	Source NodeRef                 `json:"source"`
}

// SemanticWriteResult is the success-shaped result returned by a detailed
// semantic write. Status summarizes the batch; counts and feedback preserve
// details when a batch contains more than one request.
//
// Receipts uses the package's shared AuthorityReceipt vocabulary. A fork
// receipt has Action AuthorityActionWriteFork, Subject set to the forking
// source node, and Edges holding every active branch of the fork as a
// detached copy of the authored claim.
type SemanticWriteResult struct {
	Status              SemanticWriteStatus   `json:"status"`
	Written             int                   `json:"written"`
	AlreadyClaimed      bool                  `json:"already_claimed"`
	AlreadyClaimedCount int                   `json:"already_claimed_count"`
	Notices             []SemanticWriteNotice `json:"notices"`
	Receipts            []AuthorityReceipt    `json:"receipts"`
}

// IsAlreadyClaimed reports the idempotent duplicate outcome without requiring
// callers to compare the status string directly.
func (r SemanticWriteResult) IsAlreadyClaimed() bool {
	return r.Status == SemanticWriteStatusAlreadyClaimed || r.AlreadyClaimed
}

// NewWriteForkNotice and NewWriteForkReceipt are the two constructors the graph
// write path (palace-graph-mutation.v1.md) and the maintenance audit both build
// a write-fork report through, so the one vocabulary above has one producer
// shape rather than two hand-assembled literals. source is the node whose
// outgoing exclusionary claims fork; branches are every active branch.
func NewWriteForkNotice(source NodeRef) SemanticWriteNotice {
	return SemanticWriteNotice{Kind: SemanticWriteNoticeForkCreated, Source: source}
}

// NewWriteForkReceipt explains one fork condition. Its Nodes are the branch
// targets in canonical order and its Edges are the authored claims, detached.
func NewWriteForkReceipt(source NodeRef, branches []ClassedSemanticEdge) AuthorityReceipt {
	targets := make([]NodeRef, 0, len(branches))
	for _, branch := range branches {
		targets = append(targets, branch.To)
	}
	subject := source
	receipt := newAuthorityReceipt(
		AuthorityActionWriteFork,
		&subject,
		"forked",
		"the source has more than one active exclusionary claim; every branch is reported and none is selected",
		branches,
	)
	receipt.Nodes = authoritySortNodes(targets)
	return receipt
}
