// ported from gormlin-app internal/palace/authority_duplicates.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. Stays with the authority
// stage (ruling 37). Fork and cycle remain errors the stage handles best-effort
// rather than resolving: a duplicate_of fork stays uncollapsed with its warning
// and every node stays addressable by its own id
// (contracts/catalog/palace-authority-maintenance.v1.md, "Duplicate collapse is
// best-effort by design"). validateSemanticNodeRef is
// graph_semantic_edge.go's, which landed with the crosslink types.
// divergences: none.
// Test carried: authority_duplicates_test.go, whole file, assertions unchanged.
package palace

import (
	"errors"
	"fmt"
)

// DuplicateCandidate is one result in the candidate pool supplied by the
// caller. Result is opaque to the authority layer: the layer changes only the
// node identity and leaves ranking or document data with its owner.
type DuplicateCandidate struct {
	Node   NodeRef
	Result any
}

// DuplicateCollapsedResult is one result after duplicate identities have
// been resolved. The candidate's Result is retained; if a canonical result
// was present, its payload wins over a payload from a duplicate candidate.
//
// Receipt explains why one result represents more than one node: its Subject
// is the canonical node, its Nodes are the absorbed duplicates, and its Edges
// are the active duplicate_of claims that caused the absorption. Collapse is
// therefore auditable in place and loses no history.
type DuplicateCollapsedResult struct {
	Node    NodeRef
	Result  any
	Receipt AuthorityReceipt
}

// DuplicateDirectAccess preserves addressability by original node id.
// DuplicateOf includes active AND retracted claims with their state intact,
// so collapsing a duplicate into its canonical node never destroys the
// history that produced the collapse.
type DuplicateDirectAccess struct {
	Node        NodeRef
	Result      any
	Canonical   NodeRef
	DuplicateOf []ClassedSemanticEdge
}

// DuplicateCollapseView is the read result: Results is collapsed, while ByID
// includes nodes named by claims even when the candidate pool omitted them.
type DuplicateCollapseView struct {
	Results []DuplicateCollapsedResult
	ByID    map[NodeRef]DuplicateDirectAccess
}

// ErrDuplicateCollapseFork means one node has more than one active target;
// the read fails rather than silently choosing a canonical target.
var ErrDuplicateCollapseFork = errors.New("duplicate_of fork")

// ErrDuplicateCollapseCycle means active claims do not terminate at a canonical node.
var ErrDuplicateCollapseCycle = errors.New("duplicate_of cycle")

// CollapseDuplicateResults resolves duplicate chains in candidates and returns
// collapsed and direct-by-id views. Exclusion is deliberately not performed;
// the caller supplies the post-projection candidate pool. A claim is active
// only for semantic duplicate_of rows with Retracted == false. Validity times
// are retained but not interpreted, matching the wave-3 read filter.
func CollapseDuplicateResults(candidates []DuplicateCandidate, edges []ClassedSemanticEdge) (DuplicateCollapseView, error) {
	resolver := dupResolver{
		next:   make(map[NodeRef]NodeRef),
		nodes:  make(map[NodeRef]struct{}, len(candidates)),
		claims: make(map[NodeRef][]ClassedSemanticEdge),
	}
	candidateByNode := make(map[NodeRef]DuplicateCandidate, len(candidates))

	for index, candidate := range candidates {
		if err := validateSemanticNodeRef(candidate.Node, "candidate"); err != nil {
			return DuplicateCollapseView{}, fmt.Errorf("duplicate collapse candidate %d: %w", index, err)
		}
		resolver.nodes[candidate.Node] = struct{}{}
		if _, exists := candidateByNode[candidate.Node]; !exists {
			candidateByNode[candidate.Node] = candidate
		}
	}

	var activeClaims []ClassedSemanticEdge
	for index, row := range edges {
		// Retracted rows are kept for the direct-access history below, so the
		// class/relation filter is applied here and retraction only further on.
		if row.Class != EdgeClassSemantic || row.RelationType != RelationDuplicateOf {
			continue
		}
		if err := validateSemanticNodeRef(row.From, "from"); err != nil {
			return DuplicateCollapseView{}, fmt.Errorf("duplicate collapse edge %d: %w", index, err)
		}
		if err := validateSemanticNodeRef(row.To, "to"); err != nil {
			return DuplicateCollapseView{}, fmt.Errorf("duplicate collapse edge %d: %w", index, err)
		}

		resolver.nodes[row.From] = struct{}{}
		resolver.nodes[row.To] = struct{}{}
		claim := authorityCloneEdge(row)
		resolver.claims[row.From] = append(resolver.claims[row.From], claim)
		if row.Retracted {
			continue
		}
		if previous, exists := resolver.next[row.From]; exists && previous != row.To {
			return DuplicateCollapseView{}, fmt.Errorf("%w: %s targets both %s and %s", ErrDuplicateCollapseFork,
				row.From.String(), previous.String(), row.To.String())
		}
		resolver.next[row.From] = row.To
		activeClaims = append(activeClaims, claim)
	}

	nodes := dupSortedNodes(resolver.nodes)
	canonicalByNode := make(map[NodeRef]NodeRef, len(nodes))
	for _, node := range nodes {
		canonical, err := resolver.resolve(node)
		if err != nil {
			return DuplicateCollapseView{}, err
		}
		canonicalByNode[node] = canonical
	}

	absorbedByCanonical := make(map[NodeRef][]NodeRef)
	for node, canonical := range canonicalByNode {
		if node != canonical {
			absorbedByCanonical[canonical] = append(absorbedByCanonical[canonical], node)
		}
	}
	for canonical := range absorbedByCanonical {
		absorbedByCanonical[canonical] = authoritySortNodes(absorbedByCanonical[canonical])
	}

	claimsByCanonical := make(map[NodeRef][]ClassedSemanticEdge)
	for _, claim := range activeClaims {
		canonical := canonicalByNode[claim.From]
		claimsByCanonical[canonical] = append(claimsByCanonical[canonical], claim)
	}
	for canonical := range claimsByCanonical {
		authoritySortEdges(claimsByCanonical[canonical])
	}
	for source := range resolver.claims {
		authoritySortEdges(resolver.claims[source])
	}

	byID := make(map[NodeRef]DuplicateDirectAccess, len(nodes))
	for _, node := range nodes {
		candidate := candidateByNode[node]
		byID[node] = DuplicateDirectAccess{
			Node:        node,
			Result:      candidate.Result,
			Canonical:   canonicalByNode[node],
			DuplicateOf: authorityCloneEdges(resolver.claims[node]),
		}
	}

	collapsed := make([]DuplicateCollapsedResult, 0, len(candidates))
	emitted := make(map[NodeRef]struct{}, len(candidates))
	for _, candidate := range candidates {
		canonical := canonicalByNode[candidate.Node]
		if _, alreadyEmitted := emitted[canonical]; alreadyEmitted {
			continue
		}
		emitted[canonical] = struct{}{}

		payload := candidate.Result
		if canonicalCandidate, exists := candidateByNode[canonical]; exists {
			payload = canonicalCandidate.Result
		}
		subject := canonical
		receipt := newAuthorityReceipt(
			AuthorityActionDuplicateCollapse,
			&subject,
			"collapsed",
			"duplicates are presented under their canonical node; every claim stays addressable by its original id",
			claimsByCanonical[canonical],
		)
		receipt.Nodes = append([]NodeRef(nil), absorbedByCanonical[canonical]...)
		collapsed = append(collapsed, DuplicateCollapsedResult{
			Node:    canonical,
			Result:  payload,
			Receipt: receipt,
		})
	}

	return DuplicateCollapseView{Results: collapsed, ByID: byID}, nil
}

// Direct returns a detached direct-access record for node. A missing node is
// distinct from a present node whose opaque Result is nil.
func (view DuplicateCollapseView) Direct(node NodeRef) (DuplicateDirectAccess, bool) {
	access, ok := view.ByID[node]
	if !ok {
		return DuplicateDirectAccess{}, false
	}
	access.DuplicateOf = authorityCloneEdges(access.DuplicateOf)
	return access, true
}

type dupResolver struct {
	next   map[NodeRef]NodeRef
	nodes  map[NodeRef]struct{}
	claims map[NodeRef][]ClassedSemanticEdge
	state  map[NodeRef]uint8
	final  map[NodeRef]NodeRef
}

func (resolver *dupResolver) resolve(node NodeRef) (NodeRef, error) {
	if resolver.final == nil {
		resolver.final = make(map[NodeRef]NodeRef)
	}
	if canonical, ok := resolver.final[node]; ok {
		return canonical, nil
	}
	if resolver.state == nil {
		resolver.state = make(map[NodeRef]uint8)
	}
	switch resolver.state[node] {
	case 1:
		return NodeRef{}, fmt.Errorf("%w at %s", ErrDuplicateCollapseCycle, node.String())
	case 2:
		return resolver.final[node], nil
	}

	resolver.state[node] = 1
	target, ok := resolver.next[node]
	if !ok {
		resolver.state[node] = 2
		resolver.final[node] = node
		return node, nil
	}
	canonical, err := resolver.resolve(target)
	if err != nil {
		return NodeRef{}, err
	}
	resolver.state[node] = 2
	resolver.final[node] = canonical
	return canonical, nil
}

func dupSortedNodes(nodes map[NodeRef]struct{}) []NodeRef {
	sorted := make([]NodeRef, 0, len(nodes))
	for node := range nodes {
		sorted = append(sorted, node)
	}
	return authoritySortNodes(sorted)
}
