// ported from gormlin-app internal/palace/graph_context.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: BuildGraphContext becomes a free function over one View
// instead of an *Engine method taking e.mu.RLock; view.Memory/OutEdges/
// InEdges replace the locked memories/outEdges/inEdges maps, and the View's
// own borrowed []Edge slices replace *Edge pointer walks. The quarry's
// semanticClaimAdjacency (citation_isolation.go, owned elsewhere per the
// port manifest's ownership note under palace-similarity.v1.md/graph-query)
// is reimplemented locally as crosslinkSemanticEdges, scoped to this file
// under a crosslink-only name so it never collides with that leaf's own
// symbol when it lands. GraphContext and GraphEdge are declared here rather
// than in types.go: the quarry has them in types.go, but that file is the
// Store owner's (ruling 35's shared-file list) and this contract's manifest
// row does not ask the Store owner to add them, so they are declared in the
// one file that produces them instead.
// divergences: the 30-plus-seed cap, the edge dedup key, Truncated's exactness
// and OmittedNodes' documented undercount at depth>=2 all port unchanged
// (contradiction 5). ONE BEHAVIORAL DIVERGENCE FROM THE QUARRY (ruling 60,
// prime, 2026-09-22): deterministic order per contract. The quarry rendered its
// node map by `for id := range visited`, Go map order, while
// palace-graph-query.v1.md requires "ascending memory ID at every step,
// including node rendering". The render pass below walks a sorted id slice and
// publishes that order as GraphContext.NodeOrder, so the order the stage used is
// observable state rather than an unobservable claim. graph_context_wire.go's
// own ascending sort stays as the belt-and-braces the same ruling keeps.
package palace

import (
	"context"
	"slices"
)

const maxGraphNodes = 30

// GraphContext is the BFS-expanded neighborhood around a set of seed
// memories, built by BuildGraphContext.
type GraphContext struct {
	Nodes      map[int64]string
	Edges      []GraphEdge
	SeedIDs    []int64
	TotalEdges int
	// Truncated reports whether the BFS was cut short by the node cap, exact
	// at every depth: it is true whenever the queue still held unexplored
	// items or a neighbour was rejected while its parent was in flight, and
	// it is never set for an ordinary depth-limit stop. Use this field, not
	// OmittedNodes, to answer "was the result complete."
	Truncated bool
	// OmittedNodes counts neighbours dropped because the cap was already
	// full when they were first encountered. It is exact only at depth 1; at
	// depth >= 2 it is a lower bound that can read exactly zero even when
	// the cap genuinely cut real nodes further out, because a whole
	// unexamined subtree behind a still-queued node never touches this
	// counter. See graph_context_test.go for the measured cases.
	OmittedNodes int
	// NodeOrder is the ascending memory-id order the render pass actually
	// walked, published so the order is observable and not merely asserted
	// (ruling 60). It holds exactly the keys of Nodes, ascending. It is empty
	// when no node was rendered.
	NodeOrder []int64
}

type GraphEdge struct {
	Source   int64
	Target   int64
	Type     string
	Strength float64
}

// BuildGraphContext is a pure stage over one View: it reads Memory and edge
// rows, computes with no lock held (the View already borrowed its state with
// no lock), and returns a detached GraphContext. mode is "summary" (default)
// or "full". Only semantic-class rows participate, per this contract's Graph
// context section; citation and similarity rows never enter a context walk
// or its caps. A cancelled context propagates its own error and returns no
// partial GraphContext.
func BuildGraphContext(ctx context.Context, view View, seedIDs []int64, depth int, mode string) (*GraphContext, error) {
	if depth <= 0 {
		depth = 1
	}
	if mode == "" {
		mode = "summary"
	}

	gctx := &GraphContext{
		Nodes:   make(map[int64]string),
		SeedIDs: seedIDs,
	}

	visited := make(map[int64]bool)
	// dropped tracks DISTINCT neighbour ids rejected below because the cap
	// was already full when they were first encountered — see the quarry's
	// original comment (preserved in intent): a map, not a counter, so the
	// same node rejected from both an out-edge and an in-edge, or from two
	// different current nodes, counts once.
	dropped := make(map[int64]bool)
	type queueItem struct {
		id    int64
		depth int
	}
	queue := make([]queueItem, 0, len(seedIDs))

	for _, id := range seedIDs {
		if _, exists := view.Memory(id); exists {
			visited[id] = true
			queue = append(queue, queueItem{id, 0})
		}
	}

	var allEdges []GraphEdge
	totalEdgeCount := 0
	cap := maxGraphNodes + len(seedIDs)

	type edgeDedupKey struct {
		source, target int64
		relType        string
	}
	seenEdges := make(map[edgeDedupKey]bool)

	for len(queue) > 0 && len(visited) < cap {
		if err := memoryContext(ctx); err != nil {
			return nil, err
		}
		current := queue[0]
		queue = queue[1:]

		mem, exists := view.Memory(current.id)
		if !exists {
			continue
		}

		// Clamp foundational nodes to depth 1 to prevent hub explosion.
		maxDepth := depth
		if mem.Foundational && current.depth > 0 {
			maxDepth = 1
		}
		if current.depth >= maxDepth {
			continue
		}

		for _, e := range crosslinkSemanticEdges(view.OutEdges(current.id)) {
			key := edgeDedupKey{e.SourceID, e.TargetID, e.RelationType}
			if !seenEdges[key] {
				seenEdges[key] = true
				totalEdgeCount++
				if mode == "full" {
					allEdges = append(allEdges, GraphEdge{Source: e.SourceID, Target: e.TargetID, Type: e.RelationType, Strength: e.Strength})
				}
			}
			if !visited[e.TargetID] {
				if len(visited) < cap {
					visited[e.TargetID] = true
					queue = append(queue, queueItem{e.TargetID, current.depth + 1})
				} else {
					dropped[e.TargetID] = true
				}
			}
		}

		for _, e := range crosslinkSemanticEdges(view.InEdges(current.id)) {
			key := edgeDedupKey{e.SourceID, e.TargetID, e.RelationType}
			if !seenEdges[key] {
				seenEdges[key] = true
				totalEdgeCount++
				if mode == "full" {
					allEdges = append(allEdges, GraphEdge{Source: e.SourceID, Target: e.TargetID, Type: e.RelationType, Strength: e.Strength})
				}
			}
			if !visited[e.SourceID] {
				if len(visited) < cap {
					visited[e.SourceID] = true
					queue = append(queue, queueItem{e.SourceID, current.depth + 1})
				} else {
					dropped[e.SourceID] = true
				}
			}
		}
	}

	gctx.Truncated = len(queue) > 0 || len(dropped) > 0

	for id := range dropped {
		if !visited[id] {
			gctx.OmittedNodes++
		}
	}

	// RULING 60 — THE RENDER PASS IS ORDERED INSIDE THE STAGE. visited is a
	// map, so the quarry's `for id := range visited` decided both the rendered
	// summaries' order and, once the cap is reached, WHICH node the cap drops,
	// from Go's randomised map order. Sorting here makes two builds over one
	// Generation identical in both, which is what the contract's "ascending
	// memory ID at every step, including node rendering" asks for.
	renderOrder := make([]int64, 0, len(visited))
	for id := range visited {
		renderOrder = append(renderOrder, id)
	}
	slices.Sort(renderOrder)

	nodeCount := 0
	for _, id := range renderOrder {
		if nodeCount >= cap {
			gctx.OmittedNodes++
			continue
		}
		mem, exists := view.Memory(id)
		if !exists {
			continue
		}
		if mode == "summary" {
			gctx.Nodes[id] = graphContextNodeSummary(view, mem)
		} else {
			subj := mem.Subject
			if subj == "" {
				subj = truncateGraphContextStr(mem.Content, 60)
			}
			gctx.Nodes[id] = subj
		}
		gctx.NodeOrder = append(gctx.NodeOrder, id)
		nodeCount++
	}

	if mode == "full" {
		gctx.Edges = allEdges
	}
	gctx.TotalEdges = totalEdgeCount
	return gctx, nil
}

// crosslinkSemanticEdges filters a View's borrowed edge slice down to
// semantic-class rows only, before a caller can count, traverse, cap or
// render the graph. Citation and similarity rows are derived projections,
// not authored claims, and never enter a context walk.
func crosslinkSemanticEdges(edges []Edge) []Edge {
	filtered := make([]Edge, 0, len(edges))
	for _, edge := range edges {
		if edge.Class != EdgeClassSemantic {
			continue
		}
		filtered = append(filtered, edge)
	}
	return filtered
}
