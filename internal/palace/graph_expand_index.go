package palace

// graph_expand_index.go - Gormlin-native (gormlin_bugs:589). The expand
// action's whole-database part, held per database for the saved state it was
// built at (graph_walk_index.go).

import "context"

// graphExpandKey is everything the index reads: the saved state, the archive
// scope (current intent hides archived memories) and the derived similarity
// edges appended to the stored ones.
type graphExpandKey struct {
	database   string
	sequence   uint64
	digest     string
	graph      uint64
	activeOnly bool
	derived    graphWalkDerivedKey
}

// expandIndex returns the index for view's state, built now or held from an
// earlier call at the same state.
func (svc *GraphContextService) expandIndex(ctx context.Context, view View, database string, activeOnly bool, derived *similarityDerived) (*graphWalkIndex, error) {
	gen := view.Generation()
	key := graphExpandKey{database: database, sequence: gen.Sequence, digest: gen.Digest, graph: gen.GraphRevision,
		activeOnly: activeOnly, derived: graphWalkDerivedKeyOf(derived)}
	slot, _ := svc.expandSlots.LoadOrStore(database, &graphWalkSlot{})
	return slot.(*graphWalkSlot).get(key, func() (*graphWalkIndex, error) {
		edges, refused, err := liftViewSemanticEdges(ctx, view, database)
		if err != nil {
			return nil, err
		}
		// Under current intent an archived memory is never walked to or through and
		// spends no cap (Jeff 2026-12-01 14:00 PT, "Hide on current"); historical
		// keeps every row.
		edges, skippedArchived := recallScopedClaims(view, database, edges, activeOnly)
		edges = append(edges, derived.claims(database)...)
		return newGraphWalkIndex(edges, skippedArchived, refused), nil
	})
}
