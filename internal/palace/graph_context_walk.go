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

// graphContextWalker holds one walk's collected edges and omissions across its
// two phases.
type graphContextWalker struct {
	view       View
	seen       map[graphContextEdgeKey]GraphEdge
	omitted    map[int64]bool
	activeOnly bool
	// skipped holds the edges left out because their far end is archived and
	// the caller asked for active memories only.
	skipped map[graphContextEdgeKey]bool
}

// walkGraphContext selects one sorted BFS frontier at a time. It still examines
// all admitted nodes at an expandable depth after the cap is full: only an
// actually omitted neighbor, not an unexpanded leaf in the queue, is truncation.
//
// Every stored class is traversed (Jeff 2026-12-01: "no edges means no graph"),
// and, when derived is non-nil, the similarity projection's neighbor lists as
// derived "similar" edges in both directions. The node cap goes to stored edges
// first at EVERY depth (Prime ruling R4, 2026-12-01): phase one walks stored
// edges alone to the full depth; phase two walks stored plus derived edges and
// only derived-reached nodes spend what is left of the cap, so a node a stored
// edge reaches at hop 2 is never crowded out by similar neighbors at hop 1.
// With activeOnly (recall with archive=active, Jeff 12:53 PT: "The search
// itself should ignore memories with an archived flag"), an archived memory is
// neither a node nor an edge end and never spends the cap.
func walkGraphContext(ctx context.Context, view View, seeds []int64, depth, limit int, derived *similarityDerived, activeOnly bool) (map[int64]bool, []GraphEdge, map[int64]bool, int, error) {
	w := &graphContextWalker{view: view, seen: make(map[graphContextEdgeKey]GraphEdge), omitted: make(map[int64]bool),
		activeOnly: activeOnly, skipped: make(map[graphContextEdgeKey]bool)}
	visited, err := w.levels(ctx, seeds, depth, limit, nil, nil)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	if derived != nil {
		stored := visited
		if visited, err = w.levels(ctx, seeds, depth, limit, derived, stored); err != nil {
			return nil, nil, nil, 0, err
		}
		for id := range stored {
			visited[id] = true
		}
	}
	edges := make([]GraphEdge, 0, len(w.seen))
	for _, edge := range w.seen {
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
	return visited, edges, w.omitted, len(w.skipped), nil
}

// levels is one BFS to depth. A node in free (phase one's admissions) is
// admitted without spending the cap; any other node spends one slot, stored
// reached before derived reached, then by memory id.
func (w *graphContextWalker) levels(ctx context.Context, seeds []int64, depth, limit int, derived *similarityDerived, free map[int64]bool) (map[int64]bool, error) {
	visited := make(map[int64]bool)
	frontier := make([]int64, 0, len(seeds))
	for _, id := range seeds {
		if _, ok := w.view.Memory(id); ok && !visited[id] {
			visited[id] = true
			frontier = append(frontier, id)
		}
	}
	admitted := len(visited)
	if free != nil {
		admitted = len(free)
	}
	for level := 0; level < depth && len(frontier) > 0; level++ {
		candidates := make(map[int64]int) // id -> best priority (0 stored, 1 derived)
		for _, id := range frontier {
			if err := memoryContext(ctx); err != nil {
				return nil, err
			}
			memory, ok := w.view.Memory(id)
			if !ok || (level > 0 && memory.Foundational) {
				continue
			}
			for _, edge := range w.view.OutEdges(id) {
				w.collect(candidates, visited, edge, edge.TargetID, false)
			}
			for _, edge := range w.view.InEdges(id) {
				w.collect(candidates, visited, edge, edge.SourceID, false)
			}
			for _, record := range derived.out(id) {
				w.collect(candidates, visited, derived.edge(id, record), record.Target, true)
			}
			for _, reverse := range derived.in(id) {
				w.collect(candidates, visited, derived.edge(reverse.source, reverse.record), reverse.source, true)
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
			switch {
			case free[id]:
				visited[id] = true
				frontier = append(frontier, id)
			case admitted < limit:
				visited[id] = true
				frontier = append(frontier, id)
				admitted++
			default:
				w.omitted[id] = true
			}
		}
	}
	return visited, nil
}

func (w *graphContextWalker) collect(candidates map[int64]int, visited map[int64]bool, edge Edge, neighbor int64, derived bool) {
	key := graphContextEdgeKey{edge.SourceID, edge.TargetID, edge.RelationType, edge.Class}
	far, exists := w.view.Memory(neighbor)
	if exists && w.activeOnly && far.IsArchived {
		w.skipped[key] = true
		return
	}
	row := GraphEdge{Source: edge.SourceID, Target: edge.TargetID, Type: edge.RelationType, Strength: edge.Strength, Class: edge.Class, Derived: derived}
	if old, ok := w.seen[key]; !ok || cmp.Compare(row.Strength, old.Strength) < 0 {
		w.seen[key] = row
	}
	if !visited[neighbor] && exists {
		priority := 0
		if derived {
			priority = 1
		}
		if old, ok := candidates[neighbor]; !ok || priority < old {
			candidates[neighbor] = priority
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
