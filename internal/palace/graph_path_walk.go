// ported from the earlier implementation
// ported 2026-09-21
// seam adaptation: owned by palace-crosslink. Walks lifted ClassedSemanticEdge rows only, so it may treat an
// unchanged GraphRevision as fresh. authorityEdgeSortKey is imported from the
// authority-maintenance owner (authority_common.go); the GraphExpansion* value
// types come from graph_expansion_types.go and EdgeDirection from types.go.
// The private helpers below walkSemanticPaths are split verbatim into
// graph_path_walk_support.go for the 300-line file limit.
// divergences: file split only; no behaviour change.
package palace

import (
	"errors"
	"fmt"
	"sort"
)

const walkMaxHops = 2

// These aliases retain the concise implementation names while making the
// walk output and its hop values the same types consumed by receipts.
type walkHop = GraphExpansionHop
type walkPathNode = GraphExpansionPath
type walkCapHit = GraphExpansionCapHit
type walkResult = GraphExpansionWalk

const (
	walkCapHopBudget   = GraphExpansionCapHopBudget
	walkCapFanout      = GraphExpansionCapFanout
	walkCapVisitedNode = GraphExpansionCapVisitedNode
)

var (
	errWalkPolicyRequired     = errors.New("palace: path walk policy is required")
	errWalkHopBudgetInvalid   = errors.New("palace: path walk hop budget must be between 0 and 2")
	errWalkFanoutCapNegative  = errors.New("palace: path walk fanout cap must not be negative")
	errWalkVisitedCapNegative = errors.New("palace: path walk visited-node cap must not be negative")
)

type walkCandidate struct {
	next      NodeRef
	direction EdgeDirection
	edge      ClassedSemanticEdge
}

type walkFrontierNode struct {
	node NodeRef
	seed NodeRef
	path []walkHop
}

// WalkSemanticPaths performs a deterministic, breadth-first walk over typed
// semantic edges. fanoutCap limits walkable edge candidates per frontier node;
// visitedNodeCap includes unique seed nodes and newly reached nodes. A zero
// cap is valid and takes no candidates; negative caps are errors.
//
// Retracted rows are excluded before policy evaluation. Every stored class
// and the derived similar edges reach the policy; a derived class (citation,
// similarity) is admitted by its class (graphEdgeWalkable), every other row by
// the relation policy. This function does no scoring or relevance judgment.
func WalkSemanticPaths(
	seeds []NodeRef,
	edges []ClassedSemanticEdge,
	policy GraphWalkPolicy,
	fanoutCap int,
	visitedNodeCap int,
) (GraphExpansionWalk, error) {
	return walkSemanticPaths(seeds, edges, policy, fanoutCap, visitedNodeCap)
}

// WalkGraphExpansion is the named integration entry point for callers that
// want the complete walk-to-receipt data path. It makes the concrete policy
// type explicit while WalkSemanticPaths remains the lower-level typed walk.
func WalkGraphExpansion(
	seeds []NodeRef,
	edges []ClassedSemanticEdge,
	policy GraphExpansionPolicy,
	fanoutCap int,
	visitedNodeCap int,
) (GraphExpansionWalk, error) {
	return WalkSemanticPaths(seeds, edges, policy, fanoutCap, visitedNodeCap)
}

func walkSemanticPaths(
	seeds []NodeRef,
	edges []ClassedSemanticEdge,
	policy GraphWalkPolicy,
	fanoutCap int,
	visitedNodeCap int,
) (walkResult, error) {
	return walkSemanticPathsOver(seeds, walkBuildAdjacency(edges), policy, fanoutCap, visitedNodeCap)
}

// walkSemanticPathsOver is the walk over an adjacency built earlier by
// walkBuildAdjacency. The walk only reads it, so one built for a saved state of
// the database serves every walk of that state, and the walk's own work follows
// the seeds and what they reach.
func walkSemanticPathsOver(
	seeds []NodeRef,
	adjacency map[NodeRef][]walkCandidate,
	policy GraphWalkPolicy,
	fanoutCap int,
	visitedNodeCap int,
) (walkResult, error) {
	if policy == nil {
		return walkResult{}, errWalkPolicyRequired
	}
	if fanoutCap < 0 {
		return walkResult{}, errWalkFanoutCapNegative
	}
	if visitedNodeCap < 0 {
		return walkResult{}, errWalkVisitedCapNegative
	}
	hopBudget := policy.HopBudget()
	if hopBudget < 0 || hopBudget > walkMaxHops {
		return walkResult{}, fmt.Errorf("%w: got %d", errWalkHopBudgetInvalid, hopBudget)
	}

	seedNodes, err := walkSortedUniqueSeeds(seeds)
	if err != nil {
		return walkResult{}, err
	}

	result := walkResult{}
	visited := make(map[NodeRef]struct{}, min(len(seedNodes), visitedNodeCap))
	frontier := make([]walkFrontierNode, 0, len(seedNodes))
	seedTaken := min(len(seedNodes), visitedNodeCap)
	for _, seed := range seedNodes[:seedTaken] {
		visited[seed] = struct{}{}
		frontier = append(frontier, walkFrontierNode{node: seed, seed: seed})
	}
	if seedTaken < len(seedNodes) {
		result.CapHits = append(result.CapHits, walkCapHit{
			Kind:       walkCapVisitedNode,
			At:         seedNodes[seedTaken], // first seed omitted at this boundary
			Depth:      -1,
			Candidates: len(seedNodes),
			Taken:      seedTaken,
		})
	}
	result.VisitedNodes = len(visited)

	for depth := 0; len(frontier) > 0; depth++ {
		sort.SliceStable(frontier, func(left, right int) bool {
			return frontier[left].node.String() < frontier[right].node.String()
		})
		nextFrontier := make([]walkFrontierNode, 0)
		for _, current := range frontier {
			candidates := walkWalkableCandidates(adjacency[current.node], policy)
			if len(candidates) == 0 {
				continue
			}
			if depth >= hopBudget {
				result.CapHits = append(result.CapHits, walkCapHit{
					Kind:       walkCapHopBudget,
					At:         current.node,
					Depth:      depth,
					Candidates: len(candidates),
				})
				continue
			}

			takenByFanout := len(candidates)
			if takenByFanout > fanoutCap {
				takenByFanout = fanoutCap
				result.CapHits = append(result.CapHits, walkCapHit{
					Kind:       walkCapFanout,
					At:         current.node,
					Depth:      depth,
					Candidates: len(candidates),
					Taken:      takenByFanout,
				})
			}

			newCandidates := make([]walkCandidate, 0, takenByFanout)
			considered := make(map[NodeRef]struct{}, takenByFanout)
			for _, candidate := range candidates[:takenByFanout] {
				if _, alreadyConsidered := considered[candidate.next]; alreadyConsidered {
					continue
				}
				considered[candidate.next] = struct{}{}
				if _, alreadyVisited := visited[candidate.next]; alreadyVisited {
					continue
				}
				newCandidates = append(newCandidates, candidate)
			}

			available := visitedNodeCap - len(visited)
			takenByVisited := min(len(newCandidates), max(available, 0))
			if takenByVisited < len(newCandidates) {
				result.CapHits = append(result.CapHits, walkCapHit{
					Kind:       walkCapVisitedNode,
					At:         current.node,
					Depth:      depth,
					Candidates: len(newCandidates),
					Taken:      takenByVisited,
				})
			}

			for _, candidate := range newCandidates[:takenByVisited] {
				visited[candidate.next] = struct{}{}
				path := walkAppendHop(current.path, current.node, candidate)
				pathNode := walkPathNode{
					Seed: current.seed,
					Node: candidate.next,
					Path: walkCloneHops(path),
				}
				result.Nodes = append(result.Nodes, pathNode)
				nextFrontier = append(nextFrontier, walkFrontierNode{node: candidate.next, seed: current.seed, path: path})
			}
		}
		if depth >= hopBudget {
			break
		}
		frontier = nextFrontier
	}

	result.VisitedNodes = len(visited)
	return result, nil
}
