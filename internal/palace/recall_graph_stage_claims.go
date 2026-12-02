package palace

// Provenance: ported from the earlier implementation (2026-09-21). Named
// split of recall_graph_stage.go for the 300-line file limit.
// Recall stage 1: one claims snapshot is taken from the View's edges for the
// entire call, so the candidate-pool exclusion in stage 2 and the authority
// stage in stage 7 cannot see two different graphs.
//
// Adaptation at the type seam: e.mu.RLock()/e.outEdges become View.EachEdge,
// which already yields each logical row once in deterministic order, so
// classAwareEdgeDedupKey's manual dedup is dropped as redundant rather than
// reimplemented. graphClaimFromEdge's hand-built SemanticEdge becomes a call
// to LiftStoredEdge (graph_typed_edge_lift.go, the crosslink owner's
// one-directional identity bridge) so this leaf never builds a
// second NodeRef-from-memory-ID mapping. authority is the subset of graph
// with Class == EdgeClassSemantic — the only class types.go documents as
// carrying an authored claim ("Only EdgeClassSemantic carries an authored
// claim; citation and similarity rows are rebuildable derived state") —
// replacing semanticAuthorityClaimFromEdge, which is graph-mutation's helper
// (the similarity isolation rule) and not
// imported here.
//
// A row LiftStoredEdge refuses (non-finite or negative strength, zero
// created-at) is skipped rather than aborting the whole snapshot: one
// malformed legacy row must not make every other row's claim status
// unreadable. The skip is not silent — GraphAndAuthorityClaims returns the
// skipped count so the caller can log it.

import "context"

// GraphAndAuthorityClaims takes the one claims snapshot stage 1 requires from
// view's edges, in the View's own deterministic order. graph is every active
// relation, derived-class row and unclassified row lifted to a claim; authority is graph's subset carrying
// Class == EdgeClassSemantic. skipped counts rows LiftStoredEdge refused
// (logged by the caller, not here — this function does no diagnostics
// logging of its own module).
func GraphAndAuthorityClaims(ctx context.Context, database string, view View) (authority, graph []ClassedSemanticEdge, skipped int, err error) {
	err = view.EachEdge(ctx, func(edge Edge) bool {
		// A derived-class row (a citation "references" row) is walked by its
		// class, and an unclassified (unlabeled legacy) row is walked too (Prime
		// ruling R5, 2026-12-01: every stored class, counted as "unclassified");
		// any other row needs an active registered relation. An unclassified row
		// never enters authority.
		definition, lookupErr := LookupRelationType(edge.RelationType)
		if !edge.Class.IsDerived() && edge.Class != EdgeClassUnclassified && (lookupErr != nil || definition.Status != RelationStatusActive) {
			return true
		}
		lifted, liftErr := LiftStoredEdge(database, edge)
		if liftErr != nil {
			skipped++
			return true
		}
		graph = append(graph, lifted.ClassedSemanticEdge)
		if edge.Class == EdgeClassSemantic {
			authority = append(authority, lifted.ClassedSemanticEdge)
		}
		return true
	})
	return authority, graph, skipped, err
}

// recallScopedClaims drops every claim with an archived end when the recall is
// archive=active, before the walk, so an archived memory never spends the
// walk's fanout or visited-node cap (Prime ruling R1, 2026-12-01; Jeff 12:53
// PT: "The search itself should ignore memories with an archived flag"). It
// returns the kept claims and how many were dropped.
func recallScopedClaims(view View, database string, claims []ClassedSemanticEdge, activeOnly bool) ([]ClassedSemanticEdge, int) {
	if !activeOnly {
		return claims, 0
	}
	kept := make([]ClassedSemanticEdge, 0, len(claims))
	for _, claim := range claims {
		if recallClaimEndArchived(view, database, claim.From) || recallClaimEndArchived(view, database, claim.To) {
			continue
		}
		kept = append(kept, claim)
	}
	return kept, len(claims) - len(kept)
}

func recallClaimEndArchived(view View, database string, ref NodeRef) bool {
	if ref.Namespace != database {
		return false
	}
	id, ok := recallMemoryIDForNode(ref)
	if !ok {
		return false
	}
	memory, exists := view.Memory(id)
	return exists && memory.IsArchived
}
