package palace

import (
	"cmp"
	"context"
	"slices"
)

type graphContextEdgeKey struct {
	source, target int64
	relation       string
}

// walkGraphContext selects one sorted BFS frontier at a time. It still examines
// all admitted nodes at an expandable depth after the cap is full: only an
// actually omitted neighbor, not an unexpanded leaf in the queue, is truncation.
func walkGraphContext(ctx context.Context, view View, seeds []int64, depth, limit int) (map[int64]bool, []GraphEdge, map[int64]bool, error) {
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
		candidates := make(map[int64]bool)
		for _, id := range frontier {
			if err := memoryContext(ctx); err != nil {
				return nil, nil, nil, err
			}
			memory, ok := view.Memory(id)
			if !ok || (level > 0 && memory.Foundational) {
				continue
			}
			for _, edge := range crosslinkSemanticEdges(view.OutEdges(id)) {
				if err := memoryContext(ctx); err != nil {
					return nil, nil, nil, err
				}
				graphContextCollectEdge(view, seen, candidates, visited, edge, edge.TargetID)
			}
			for _, edge := range crosslinkSemanticEdges(view.InEdges(id)) {
				if err := memoryContext(ctx); err != nil {
					return nil, nil, nil, err
				}
				graphContextCollectEdge(view, seen, candidates, visited, edge, edge.SourceID)
			}
		}
		ids := make([]int64, 0, len(candidates))
		for id := range candidates {
			ids = append(ids, id)
		}
		slices.Sort(ids)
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
		return cmp.Compare(a.Strength, b.Strength)
	})
	return visited, edges, omitted, nil
}

func graphContextCollectEdge(view View, seen map[graphContextEdgeKey]GraphEdge, candidates, visited map[int64]bool, edge Edge, neighbor int64) {
	key := graphContextEdgeKey{edge.SourceID, edge.TargetID, edge.RelationType}
	row := GraphEdge{Source: edge.SourceID, Target: edge.TargetID, Type: edge.RelationType, Strength: edge.Strength}
	if old, ok := seen[key]; !ok || cmp.Compare(row.Strength, old.Strength) < 0 {
		seen[key] = row
	}
	if !visited[neighbor] {
		if _, exists := view.Memory(neighbor); exists {
			candidates[neighbor] = true
		}
	}
}
