// ported from gormlin-app internal/palace/authority_amendments.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none for BundleAmendments, amendmentEdgeBefore and
// amendmentReceipt; they port verbatim over ClassedSemanticEdge values.
// divergences: BundleAmendmentsFromStore is DROPPED, not stubbed, with the
// quarry's "errors" import
// (contracts/catalog/palace-authority-maintenance.v1.md: the *FromStore
// adapters "have no W counterpart in v1 — there is no SemanticEdgeReadStore —
// and are dropped with a header note rather than stubbed"). W's caller hands in
// the one whole-Generation claims snapshot from GraphAndAuthorityClaims, so the
// adapter's one-explicit-incoming-query-per-result-node walk has no store to
// query.
// Test carried: authority_amendments_test.go, minus
// TestBundleAmendmentsFromStoreUsesExplicitIncomingRead and
// TestBundleAmendmentsFromStoreRejectsNilStore — not carried, covered by
// TestBundleAmendmentsKeepsBaseAndOrdersActiveEdges and
// TestBundleAmendmentsFiltersRelationClassAndDirection, which assert the same
// retracted-excluded and incoming-direction rules at value level.
package palace

import "sort"

// AmendmentBundle keeps a searched base document and appends every active
// amendment that points at it. Amendments and Receipts are index-aligned: one
// AuthorityReceipt exists for each included amendment edge, even when two
// edges name the same source node at different validity times.
//
// Amending is annotative: a bundle is emitted for every input result,
// including results with no active amendments, and no result is filtered,
// reordered or replaced. This relation cannot remove a base from search
// output and never picks a winner between a base and its amendments.
type AmendmentBundle struct {
	Base       NodeRef            `json:"base"`
	Amendments []NodeRef          `json:"amendments"`
	Receipts   []AuthorityReceipt `json:"receipts"`
}

// BundleAmendments adds active semantic amends edges to the supplied result
// nodes. The input result order is preserved, and no result is filtered out.
// An amendment is active for this projection when it is a non-retracted
// semantic edge; its validity interval is retained in the receipt and its
// ValidFrom controls temporal ordering.
func BundleAmendments(results []NodeRef, edges []ClassedSemanticEdge) []AmendmentBundle {
	byBase := make(map[NodeRef][]ClassedSemanticEdge)
	for _, edge := range edges {
		if !authorityClaimActive(edge, RelationAmends) {
			continue
		}
		byBase[edge.To] = append(byBase[edge.To], edge)
	}
	for base, candidates := range byBase {
		sort.SliceStable(candidates, func(i, j int) bool {
			return amendmentEdgeBefore(candidates[i], candidates[j])
		})
		byBase[base] = candidates
	}

	bundles := make([]AmendmentBundle, 0, len(results))
	for _, base := range results {
		bundle := AmendmentBundle{Base: base}
		for _, edge := range byBase[base] {
			bundle.Amendments = append(bundle.Amendments, edge.From)
			bundle.Receipts = append(bundle.Receipts, amendmentReceipt(edge))
		}
		bundles = append(bundles, bundle)
	}
	return bundles
}

// amendmentEdgeBefore orders oldest-to-newest by ValidFrom. The shared claim
// key makes equal timestamps deterministic without changing the temporal
// meaning of the primary key.
func amendmentEdgeBefore(left, right ClassedSemanticEdge) bool {
	if left.ValidFrom.Before(right.ValidFrom) {
		return true
	}
	if right.ValidFrom.Before(left.ValidFrom) {
		return false
	}
	return authorityEdgeSortKey(left) < authorityEdgeSortKey(right)
}

func amendmentReceipt(edge ClassedSemanticEdge) AuthorityReceipt {
	base := edge.To
	return newAuthorityReceipt(
		AuthorityActionAmendmentBundle,
		&base,
		"annotated",
		"the amendment is attached to the base; neither claim is removed or ranked above the other",
		[]ClassedSemanticEdge{edge},
	)
}
