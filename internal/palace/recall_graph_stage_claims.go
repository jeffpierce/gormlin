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
// view's edges, in the View's own deterministic order. graph is every active,
// classed relation lifted to a claim; authority is graph's subset carrying
// Class == EdgeClassSemantic. skipped counts rows LiftStoredEdge refused
// (logged by the caller, not here — this function does no diagnostics
// logging of its own module).
func GraphAndAuthorityClaims(ctx context.Context, database string, view View) (authority, graph []ClassedSemanticEdge, skipped int, err error) {
	err = view.EachEdge(ctx, func(edge Edge) bool {
		if edge.Class == EdgeClassUnclassified {
			return true
		}
		// A derived-class row (a citation "references" row) is walked by its
		// class; any other row needs an active registered relation.
		definition, lookupErr := LookupRelationType(edge.RelationType)
		if !edge.Class.IsDerived() && (lookupErr != nil || definition.Status != RelationStatusActive) {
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
