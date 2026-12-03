package palace

// graph_query_derived.go — Gormlin-native. palace graph query lists the stored
// rows of a memory (paged, as before) and, in a separate DerivedEdges list,
// the similarity projection's neighbors of that memory in the requested
// direction: outgoing = its own list, incoming = every list naming it. They are
// marked Derived, relation "similar", class "similarity", strength = cosine,
// and are never stored. DerivedState says "ready" or why they are absent.

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) addDerivedGraphEdges(ctx context.Context, page *seam.PalaceGraphPage, memoryID int64) {
	page.DerivedEdges = []seam.PalaceGraphEdge{}
	if s.similarityProjectionFor() == nil {
		page.DerivedState = similarityDerivedUnwired
		return
	}
	view, err := s.AcquireView(ctx, page.Database)
	if err != nil {
		page.DerivedState = similarityErrorCause(err)
		return
	}
	defer view.Release()
	derived := similarityDerivedFor(ctx, s, view)
	page.DerivedState, page.SimilarityBuild = derived.state, derived.build
	direction := string(page.Direction)
	type pair struct {
		source int64
		record SimilarityRecord
	}
	var pairs []pair
	if direction == "outgoing" || direction == "both" {
		for _, record := range derived.out(memoryID) {
			pairs = append(pairs, pair{memoryID, record})
		}
	}
	if direction == "incoming" || direction == "both" {
		for _, reverse := range derived.in(memoryID) {
			pairs = append(pairs, pair{reverse.source, reverse.record})
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].record.Score != pairs[j].record.Score {
			return pairs[i].record.Score > pairs[j].record.Score
		}
		if pairs[i].source != pairs[j].source {
			return pairs[i].source < pairs[j].source
		}
		return pairs[i].record.Target < pairs[j].record.Target
	})
	created := derived.builtAt.UTC().Format(time.RFC3339Nano)
	for _, p := range pairs {
		page.DerivedEdges = append(page.DerivedEdges, seam.PalaceGraphEdge{
			Source: s.derivedEndpointWire(view, p.source), Target: s.derivedEndpointWire(view, p.record.Target),
			RelationType: RelationSimilar, Class: EdgeClassSimilarity.String(), ClassValue: int(EdgeClassSimilarity),
			Strength: p.record.Score, CreatedAt: created, Bidirectional: false, Derived: true})
	}
	if s.log != nil {
		s.log.Info("palace graph query derived edges", "module", "palace", "operation", "graph_query",
			"database", page.Database, "memory_id", memoryID, "direction", direction,
			"derived_edges", len(page.DerivedEdges), "similarity_state", derived.state)
	}
}

func (s *Store) derivedEndpointWire(view View, id int64) seam.PalaceGraphMemory {
	memory, ok := view.Memory(id)
	if !ok {
		return seam.PalaceGraphMemory{ID: id, Missing: true}
	}
	return s.graphMemoryWire(memory)
}
