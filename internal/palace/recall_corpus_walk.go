package palace

// recall_corpus_walk.go - Gormlin-native (gormlin_bugs:589). A recall corpus
// keeps, beside its statistics and anchors, the walk index of its claims
// (graph_walk_index.go), built by the first graph-expanded recall that reads it
// and reused by every later one at the same similarity state.

// walkIndex returns the corpus's walk index for derived: its stored claims plus
// the derived similarity edges, scoped to active memories when activeOnly.
func (c *recallCorpus) walkIndex(view View, database string, derived *similarityDerived, activeOnly bool) *graphWalkIndex {
	// The build below cannot fail, so the error is always nil.
	index, _ := c.walk.get(graphWalkDerivedKeyOf(derived), func() (*graphWalkIndex, error) {
		claims := append(append([]ClassedSemanticEdge(nil), c.graphClaims...), derived.claims(database)...)
		claims, skippedArchived := recallScopedClaims(view, database, claims, activeOnly)
		return newGraphWalkIndex(claims, skippedArchived, 0), nil
	})
	return index
}
