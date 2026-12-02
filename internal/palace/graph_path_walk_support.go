// ported from the earlier implementation
// ported 2026-09-21
// seam adaptation: named split of the earlier graph_path_walk.go for the
// project's 300-line file limit, mirroring the same split already made for
// graph_path_receipts.go/graph_path_receipt_support.go. It holds the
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
		// Every stored class and the derived similar edges are offered to the
		// policy (Jeff 2026-12-01, "no edges means no graph"); only a retracted
		// row is dropped here.
		if edge.Retracted {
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
		if graphEdgeWalkable(policy, candidate.edge, candidate.direction) {
			walkable = append(walkable, candidate)
		}
	}
	return walkable
}

// walkCandidateSortKey orders a node's candidates stored-before-derived, so a
// fanout cap spends its slots on semantic and citation rows before similar
// ones, then by neighbor, direction, relation and the claim itself.
func walkCandidateSortKey(candidate walkCandidate) string {
	priority := "0"
	if candidate.edge.Class == EdgeClassSimilarity && candidate.edge.Provenance.Source == ProvenanceSourceDerived {
		priority = "1"
	}
	return priority + "\x00" + candidate.next.String() + "\x00" + string(candidate.direction) + "\x00" +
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
