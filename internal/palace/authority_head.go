// ported from gormlin-app internal/palace/authority_head.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none for ResolveCanonicalHeads and
// supersessionHeadResolveTerminals; they port verbatim over
// ClassedSemanticEdge values and read no View, no Store and no clock.
// divergences: ResolveCanonicalHeadsFromStore is DROPPED, not stubbed
// (contracts/catalog/palace-authority-maintenance.v1.md, "the *FromStore
// adapters in authority_head.go, authority_amendments.go and
// authority_lineage.go have no W counterpart in v1 — there is no
// SemanticEdgeReadStore — and are dropped with a header note rather than
// stubbed"). The claims snapshot a W caller passes in is
// GraphAndAuthorityClaims over View.EachEdge (recall_graph_stage_claims.go),
// which is the whole database's authored-claim set for one Generation, so the
// adapter's incremental per-node Query walk has no W caller to serve. The
// quarry's "errors" import went with it.
// Test carried: authority_head_test.go, minus
// TestResolveCanonicalHeadsFromStoreUsesActiveIncomingClaims — not carried,
// covered by TestResolveCanonicalHeadsFollowsSupersessionChain and
// TestResolveCanonicalHeadsIgnoresRetractedAndNonSemanticClaims, which assert
// the same active-incoming-claim rule at value level against the dropped
// adapter's only remaining caller.
package palace

// ResolveCanonicalHeads follows active semantic supersedes claims from node
// toward newer nodes and returns every terminal node reached. A supersedes
// claim is stored from the newer node to the older node, so resolution walks
// the incoming side of each claim.
//
// The returned slice is a set represented as a slice: each NodeRef appears at
// most once. Its order is unspecified and carries no meaning. In particular,
// this function does not select a winner when multiple heads are present and
// does not alter retrieval scores or ranking.
//
// Validity timestamps are retained on the input claims but are deliberately
// not interpreted here. The typed graph's retraction bit is the only activity
// filter applied by this pure resolution operation.
func ResolveCanonicalHeads(node NodeRef, edges []ClassedSemanticEdge) []NodeRef {
	incoming := make(map[NodeRef][]NodeRef)
	for _, edge := range edges {
		if !authorityClaimActive(edge, RelationSupersedes) {
			continue
		}
		incoming[edge.To] = append(incoming[edge.To], edge.From)
	}

	return supersessionHeadResolveTerminals(node, incoming)
}

func supersessionHeadResolveTerminals(node NodeRef, incoming map[NodeRef][]NodeRef) []NodeRef {
	queue := []NodeRef{node}
	visited := map[NodeRef]struct{}{node: {}}
	heads := make([]NodeRef, 0, 1)

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]

		superseders := incoming[current]
		if len(superseders) == 0 {
			heads = append(heads, current)
			continue
		}

		for _, superseder := range superseders {
			if _, ok := visited[superseder]; ok {
				continue
			}
			visited[superseder] = struct{}{}
			queue = append(queue, superseder)
		}
	}

	return heads
}
