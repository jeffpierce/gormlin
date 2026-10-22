// ported from gormlin-app internal/palace/graph_path_walk.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: named split of the quarry graph_path_walk.go for the
// project's 300-line file bound (CLAUDE.md), mirroring the quarry's own
// graph_path_receipts.go/graph_path_receipt_support.go pair. It holds the
// walker's private seed/adjacency/hop helpers verbatim; the walk entry points
// and the breadth-first loop stay in graph_path_walk.go. No behaviour,
// signature or order changes. authorityEdgeSortKey is imported from the
// authority-maintenance owner (authority_common.go) and not redeclared.
// divergences: file split only.
package palace

import (
	"errors"
	"sort"
)

func walkSortedUniqueSeeds(seeds []NodeRef) ([]NodeRef, error) {
	for _, seed := range seeds {
		if seed == (NodeRef{}) {
			return nil, errors.New("palace: path walk seed node is required")
		}
	}
	sorted := append([]NodeRef(nil), seeds...)
	sort.SliceStable(sorted, func(left, right int) bool {
		return sorted[left].String() < sorted[right].String()
	})
	unique := sorted[:0]
	for _, seed := range sorted {
		if len(unique) == 0 || unique[len(unique)-1] != seed {
			unique = append(unique, seed)
		}
	}
	return unique, nil
}

func walkBuildAdjacency(edges []ClassedSemanticEdge) map[NodeRef][]walkCandidate {
	adjacency := make(map[NodeRef][]walkCandidate)
	for _, edge := range edges {
		if edge.Class != EdgeClassSemantic || edge.Retracted {
			continue
		}
		row := walkCloneEdge(edge)
		adjacency[row.From] = append(adjacency[row.From], walkCandidate{
			next: row.To, direction: EdgeDirectionOutgoing, edge: row,
		})
		adjacency[row.To] = append(adjacency[row.To], walkCandidate{
			next: row.From, direction: EdgeDirectionIncoming, edge: row,
		})
	}
	for node := range adjacency {
		sort.SliceStable(adjacency[node], func(left, right int) bool {
			return walkCandidateSortKey(adjacency[node][left]) < walkCandidateSortKey(adjacency[node][right])
		})
	}
	return adjacency
}

func walkWalkableCandidates(candidates []walkCandidate, policy GraphWalkPolicy) []walkCandidate {
	walkable := make([]walkCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if policy.Walkable(candidate.edge.RelationType, candidate.direction) {
			walkable = append(walkable, candidate)
		}
	}
	return walkable
}

func walkCandidateSortKey(candidate walkCandidate) string {
	return candidate.next.String() + "\x00" + string(candidate.direction) + "\x00" +
		candidate.edge.RelationType + "\x00" + authorityEdgeSortKey(candidate.edge)
}

func walkAppendHop(path []walkHop, from NodeRef, candidate walkCandidate) []walkHop {
	hops := walkCloneHops(path)
	hops = append(hops, walkHop{
		From:         from,
		To:           candidate.next,
		RelationType: candidate.edge.RelationType,
		Direction:    candidate.direction,
		Edge:         walkCloneEdge(candidate.edge),
	})
	return hops
}

func walkCloneHops(hops []walkHop) []walkHop {
	if hops == nil {
		return nil
	}
	cloned := make([]walkHop, len(hops))
	for index, hop := range hops {
		cloned[index] = hop
		cloned[index].Edge = walkCloneEdge(hop.Edge)
	}
	return cloned
}

func walkCloneEdge(edge ClassedSemanticEdge) ClassedSemanticEdge {
	clone := edge
	if edge.Evidence != nil {
		clone.Evidence = make([]string, len(edge.Evidence))
		copy(clone.Evidence, edge.Evidence)
	}
	if edge.ValidUntil != nil {
		validUntil := *edge.ValidUntil
		clone.ValidUntil = &validUntil
	}
	return clone
}
