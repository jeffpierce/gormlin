package palace

import (
	"cmp"
	"context"
	"slices"
)

type graphContextEdgeKey struct {
	source, target int64
	relation       string
	class          EdgeClass
}

// graphDerivedClassName is the class-count key for derived similar edges, kept
// apart from stored class-3 rows (legacy autolink relates_to) so neither count
// hides the other.
const graphDerivedClassName = "derived_similarity"

// walkGraphContext selects one sorted BFS frontier at a time. It still examines
// all admitted nodes at an expandable depth after the cap is full: only an
// actually omitted neighbor, not an unexpanded leaf in the queue, is truncation.
//
// Every stored class is traversed (Jeff 2026-12-01: "no edges means no graph"),
// and, when derived is non-nil, the similarity projection's neighbor lists as
// derived "similar" edges in both directions. Derived lists never name an
// archived or superseded memory: those are excluded before ranking. When the
// node cap binds, a node reached by a stored edge (semantic, citation, any
// stored class) is admitted before one reached only by a derived similar edge;
// ties go to the lower memory id.
func walkGraphContext(ctx context.Context, view View, seeds []int64, depth, limit int, derived *similarityDerived) (map[int64]bool, []GraphEdge, map[int64]bool, error) {
	visited := make(map[int64]bool)
	frontier := make([]int64, 0, len(seeds))
	for _, id := range seeds {
		if _, ok := view.Memory(id); ok && !visited[id] {
			visited[id] = true
			frontier = append(frontier, id)
		}
	}
	seen := make(map[graphContextEdgeKey]GraphEdge)
	omitted := make(map[int64]bool)
	for level := 0; level < depth && len(frontier) > 0; level++ {
		candidates := make(map[int64]int) // id -> best priority (0 stored, 1 derived)
		for _, id := range frontier {
			if err := memoryContext(ctx); err != nil {
				return nil, nil, nil, err
			}
			memory, ok := view.Memory(id)
			if !ok || (level > 0 && memory.Foundational) {
				continue
			}
			for _, edge := range view.OutEdges(id) {
				graphContextCollectEdge(view, seen, candidates, visited, edge, edge.TargetID, false)
			}
			for _, edge := range view.InEdges(id) {
				graphContextCollectEdge(view, seen, candidates, visited, edge, edge.SourceID, false)
			}
			for _, record := range derived.out(id) {
				graphContextCollectEdge(view, seen, candidates, visited, derived.edge(id, record), record.Target, true)
			}
			for _, reverse := range derived.in(id) {
				graphContextCollectEdge(view, seen, candidates, visited, derived.edge(reverse.source, reverse.record), reverse.source, true)
			}
		}
		ids := make([]int64, 0, len(candidates))
		for id := range candidates {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(a, b int64) int {
			if n := cmp.Compare(candidates[a], candidates[b]); n != 0 {
				return n
			}
			return cmp.Compare(a, b)
		})
		frontier = frontier[:0]
		for _, id := range ids {
			if len(visited) < limit {
				visited[id] = true
				frontier = append(frontier, id)
			} else {
				omitted[id] = true
			}
		}
	}
	edges := make([]GraphEdge, 0, len(seen))
	for _, edge := range seen {
		edges = append(edges, edge)
	}
	slices.SortFunc(edges, func(a, b GraphEdge) int {
		if n := cmp.Compare(a.Source, b.Source); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Target, b.Target); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Type, b.Type); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Class, b.Class); n != 0 {
			return n
		}
		return cmp.Compare(a.Strength, b.Strength)
	})
	return visited, edges, omitted, nil
}

func graphContextCollectEdge(view View, seen map[graphContextEdgeKey]GraphEdge, candidates map[int64]int, visited map[int64]bool, edge Edge, neighbor int64, derived bool) {
	key := graphContextEdgeKey{edge.SourceID, edge.TargetID, edge.RelationType, edge.Class}
	row := GraphEdge{Source: edge.SourceID, Target: edge.TargetID, Type: edge.RelationType, Strength: edge.Strength, Class: edge.Class, Derived: derived}
	if old, ok := seen[key]; !ok || cmp.Compare(row.Strength, old.Strength) < 0 {
		seen[key] = row
	}
	if !visited[neighbor] {
		if _, exists := view.Memory(neighbor); exists {
			priority := 0
			if derived {
				priority = 1
			}
			if old, ok := candidates[neighbor]; !ok || priority < old {
				candidates[neighbor] = priority
			}
		}
	}
}

// graphEdgeClassCounts counts the collected edges per class name, derived
// similar edges under their own key.
func graphEdgeClassCounts(edges []GraphEdge) (map[string]int, int) {
	counts := make(map[string]int)
	derived := 0
	for _, edge := range edges {
		if edge.Derived {
			counts[graphDerivedClassName]++
			derived++
			continue
		}
		counts[edge.Class.String()]++
	}
	return counts, derived
}
