// ported from the earlier implementation.
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. Presentation ordering
// only, clock-free: the order is derived from NodeRef identity alone, so it
// cannot drift as time passes or as claims are re-timestamped. Reads
// authoritySortNodes and newAuthorityReceipt from authority_common.go and
// authority_receipts.go, which port with this file.
// divergences: none.
// Test carried: authority_fork_heads_test.go, whole file, assertions unchanged.
package palace

import "context"

// SortForkHeads returns a detached copy of heads ordered by each NodeRef's
// canonical String representation. The copy preserves every entry, including
// repeated NodeRefs; sorting is the only transformation.
//
// IMPORTANT: this is presentation ordering ONLY. It is not a rank, winner,
// correctness signal, freshness signal, confidence signal, or authority
// decision. No head is preferred, resolved, or removed. The order is derived
// from node identity alone: it has no clock input and does not inspect any
// temporal metadata on the claims that produced these heads, so it cannot
// drift as time passes or as claims are re-timestamped.
func SortForkHeads(heads []NodeRef) []NodeRef {
	return authoritySortNodes(heads)
}

// PresentForkHeads builds the neutral presentation of an already-derived
// active head set as an AuthorityReceipt: Subject is the lineage the heads
// share and Nodes is every supplied head in canonical order.
//
// The ordering is presentation-stable ONLY; it is not a rank and does not
// choose a correct or authoritative head. This function performs no
// resolution and has no dependence on wall-clock time. The receipt records
// that fact in its Reason so a consumer reading only the data cannot mistake
// position for precedence.
func PresentForkHeads(lineage NodeRef, heads []NodeRef) AuthorityReceipt {
	return presentSortedForkHeads(lineage, SortForkHeads(heads))
}

func presentSortedForkHeads(lineage NodeRef, heads []NodeRef) AuthorityReceipt {
	receipt := newAuthorityReceipt(
		AuthorityActionForkPresentation,
		&lineage,
		"presented",
		"heads are ordered by NodeRef for stable presentation; order is not a rank and no head is selected",
		nil,
	)
	receipt.Nodes = heads
	return receipt
}

// PresentSupersessionForkHeads presents every active supersession fork in
// edges, one receipt per forked lineage.
//
// A supersedes claim is authored from the newer node to the older node (the
// relation registry names its inverse "superseded_by"), so a lineage forks
// when two or more distinct terminal nodes descend from the same older node.
// Grouping the other way
// round — one newer node superseding several older nodes — is a lineage
// merge, and the graph write path's temporal validation reports that condition
// for the write path. The heads presented here are exactly the set
// ResolveCanonicalHeads returns for the lineage, so the two projections cannot
// disagree about what a head is.
//
// A claim is active when it is a non-retracted semantic-class supersedes row;
// validity timestamps are deliberately not interpreted. This is a
// presentation projection, not resolution: order is stable only for
// rendering, no claim is selected as a winner, and duplicate paths to the same
// terminal node do not invent another head.
func PresentSupersessionForkHeads(edges []ClassedSemanticEdge) []AuthorityReceipt {
	receipts, _, err := projectSupersessionForks(context.Background(), edges, nil)
	if err != nil {
		panic(err) // background context and the unbounded pure projection cannot fail
	}
	return receipts
}
