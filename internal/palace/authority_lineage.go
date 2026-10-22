// ported from gormlin-app internal/palace/authority_lineage.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none for WalkLineage and its four private helpers; they port
// verbatim over ClassedSemanticEdge values. EdgeDirection comes from
// internal/palace/types.go (the Store owner's declaration, ruling 35, confirmed
// by the prime 2026-09-21 23:05) rather than from the quarry's unported
// graph_semantic_read.go.
// divergences: WalkLineageFromStore is DROPPED, not stubbed, with
// ErrLineageNilStore and ErrLineageOriginRequired — its error vocabulary and
// its only callers — and the quarry's "errors" and "fmt" imports
// (contracts/catalog/palace-authority-maintenance.v1.md: the *FromStore
// adapters "have no W counterpart in v1 — there is no SemanticEdgeReadStore —
// and are dropped with a header note rather than stubbed"). W's caller hands in
// the whole-Generation claims snapshot from GraphAndAuthorityClaims, so the
// adapter's per-node incremental Query walk has nothing to walk against.
// Test carried: authority_lineage_test.go, minus
// TestWalkLineageFromStoreReachesBothSidesWithoutArchiveFilter and
// TestWalkLineageFromStoreRejectsMissingStoreAndOrigin — not carried, covered
// by TestWalkLineageReturnsBothDirectionsWithReceipts,
// TestWalkLineageSurfacesForksAndReachesArchivedPredecessor and
// TestWalkLineageSkipsRetractedAndNonSemanticRows, which assert the same
// both-directions, no-archive-filter and retraction rules at value level.
package palace

// LineageHop describes one traversal step. From and To are the traversal
// direction, while Edge retains the authored direction. Consequently, a
// successor hop can travel from an older node to a newer node even though its
// Edge is authored as newer supersedes older.
//
// Receipt is the shared AuthorityReceipt for the hop; the authored claim it
// carries in Edges is the auditable provenance and evidence for this step.
type LineageHop struct {
	From      NodeRef             `json:"from"`
	To        NodeRef             `json:"to"`
	Direction EdgeDirection       `json:"direction"`
	Edge      ClassedSemanticEdge `json:"edge"`
	Receipt   AuthorityReceipt    `json:"receipt"`
}

// LineageBranch is one complete route away from the origin. Nodes and Hops
// are index-aligned: Nodes[i] is the destination of Hops[i]. A fork is kept
// visible by returning one branch for every route to a reachable leaf; shared
// prefixes may therefore occur in more than one branch.
type LineageBranch struct {
	Nodes []NodeRef    `json:"nodes"`
	Hops  []LineageHop `json:"hops"`
}

// LineageWalk contains both sides of an origin's supersession history.
// Predecessors follows outgoing supersedes claims (older nodes the current
// node supersedes). Successors follows incoming claims (newer nodes that
// supersede the current node). No node-visibility or archive filter is
// applied, so a predecessor omitted from search remains directly reachable by
// its NodeRef in a returned branch.
type LineageWalk struct {
	Origin       NodeRef         `json:"origin"`
	Predecessors []LineageBranch `json:"predecessors"`
	Successors   []LineageBranch `json:"successors"`
}

// WalkLineage projects active semantic supersedes claims into both directions
// from origin. Retracted claims and rows from every other edge class or
// relation are ignored. The input is not mutated and all returned edge data
// is detached from it.
func WalkLineage(origin NodeRef, edges []ClassedSemanticEdge) LineageWalk {
	olderByNewer := make(map[NodeRef][]ClassedSemanticEdge)
	newerByOlder := make(map[NodeRef][]ClassedSemanticEdge)
	for _, row := range edges {
		if !authorityClaimActive(row, RelationSupersedes) {
			continue
		}
		copyOfRow := authorityCloneEdge(row)
		olderByNewer[copyOfRow.From] = append(olderByNewer[copyOfRow.From], copyOfRow)
		newerByOlder[copyOfRow.To] = append(newerByOlder[copyOfRow.To], copyOfRow)
	}

	lineageSortAdjacency(olderByNewer)
	lineageSortAdjacency(newerByOlder)
	return LineageWalk{
		Origin:       origin,
		Predecessors: lineageWalkBranches(origin, olderByNewer, EdgeDirectionOutgoing),
		Successors:   lineageWalkBranches(origin, newerByOlder, EdgeDirectionIncoming),
	}
}

func lineageSortAdjacency(adjacency map[NodeRef][]ClassedSemanticEdge) {
	for node := range adjacency {
		authoritySortEdges(adjacency[node])
	}
}

func lineageWalkBranches(start NodeRef, adjacency map[NodeRef][]ClassedSemanticEdge, direction EdgeDirection) []LineageBranch {
	var visit func(NodeRef, map[NodeRef]struct{}) []LineageBranch
	visit = func(current NodeRef, path map[NodeRef]struct{}) []LineageBranch {
		rows := adjacency[current]
		if len(rows) == 0 {
			return nil
		}

		branches := make([]LineageBranch, 0, len(rows))
		for _, row := range rows {
			next := row.To
			if direction == EdgeDirectionIncoming {
				next = row.From
			}
			hop := lineageMakeHop(current, next, direction, row)

			if _, cycle := path[next]; cycle {
				// Temporal validation rejects active supersession cycles. Keep
				// the closing hop but stop this route so malformed read fixtures
				// cannot make a lineage query recurse forever.
				branches = append(branches, LineageBranch{
					Nodes: []NodeRef{next},
					Hops:  []LineageHop{hop},
				})
				continue
			}

			path[next] = struct{}{}
			children := visit(next, path)
			delete(path, next)
			if len(children) == 0 {
				branches = append(branches, LineageBranch{
					Nodes: []NodeRef{next},
					Hops:  []LineageHop{hop},
				})
				continue
			}
			for _, child := range children {
				branches = append(branches, lineagePrependBranch(next, hop, child))
			}
		}
		return branches
	}

	return visit(start, map[NodeRef]struct{}{start: {}})
}

func lineagePrependBranch(node NodeRef, hop LineageHop, child LineageBranch) LineageBranch {
	branch := LineageBranch{
		Nodes: make([]NodeRef, 1+len(child.Nodes)),
		Hops:  make([]LineageHop, 1+len(child.Hops)),
	}
	branch.Nodes[0] = node
	copy(branch.Nodes[1:], child.Nodes)
	branch.Hops[0] = hop
	copy(branch.Hops[1:], child.Hops)
	return branch
}

func lineageMakeHop(from, to NodeRef, direction EdgeDirection, row ClassedSemanticEdge) LineageHop {
	// The hop edge and the receipt's claim are separate clones: a consumer
	// that edits one explanation must not reach the other, or the store.
	return LineageHop{
		From:      from,
		To:        to,
		Direction: direction,
		Edge:      authorityCloneEdge(row),
		Receipt: newAuthorityReceipt(
			AuthorityActionLineageHop,
			&to,
			"traversed",
			"lineage hop retains the authored claim; no node is excluded, selected or ranked by the walk",
			[]ClassedSemanticEdge{row},
		),
	}
}
