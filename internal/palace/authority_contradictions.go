// ported from gormlin-app internal/palace/authority_contradictions.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. The recall authority stage
// uses the bundle-only form BuildContradictionBundles so counterparts are never
// appended to a result set (contracts/catalog/palace-authority-maintenance.v1.md:
// "Contradiction counterparts are surfaced as bundles, never appended to the
// result set"). ResolveContradictionResults ports with the file because
// BuildContradictionBundles is defined in terms of it and the audit read needs
// the same bundles; nothing in W calls the expanding form on a result set.
// divergences: none.
// Test carried: authority_contradictions_test.go, whole file, assertions
// unchanged.
package palace

import "sort"

// ContradictionBundle is a neutral presentation of one active contradiction
// claim. Sides is sorted only to make the output stable; neither position is
// authoritative and the pair is not ordered by recency, confidence or rank.
// Receipt carries the authored claim with its provenance and evidence intact.
//
// A separate bundle is emitted for each active claim. If two claims concern
// the same pair, their evidence is not merged or discarded.
type ContradictionBundle struct {
	Sides   [2]NodeRef       `json:"sides"`
	Receipt AuthorityReceipt `json:"receipt"`
}

// Claim returns the authored contradiction claim this bundle presents.
func (b ContradictionBundle) Claim() ClassedSemanticEdge {
	if len(b.Receipt.Edges) == 0 {
		return ClassedSemanticEdge{}
	}
	return b.Receipt.Edges[0]
}

// ContradictionResolution is the contradiction-aware result seam. Results
// contains the original nodes plus every counterpart reached through an
// active contradiction edge. Only original nodes seed edge matching; an
// appended counterpart does not recursively pull in unrelated claims.
//
// Contradiction is annotative: Bundles surfaces the claims that caused the
// expansion, and neither side is removed, ranked or adjudicated. The name
// "resolution" refers to resolving which nodes must be shown together, never
// to resolving which of them is correct.
type ContradictionResolution struct {
	Results []NodeRef             `json:"results"`
	Bundles []ContradictionBundle `json:"bundles"`
}

// ResolveContradictionResults expands result nodes across active semantic
// contradictions and returns the corresponding bundles.
//
// Only EdgeClassSemantic rows with the registered RelationContradicts
// relation participate, and a row is active when it is not retracted. Either
// endpoint may be present in results; the other endpoint is then retained in
// Results so a caller can fetch and search both sides. Input order is not
// allowed to alter bundle order, and all returned claim data is detached from
// the input.
func ResolveContradictionResults(results []NodeRef, edges []ClassedSemanticEdge) ContradictionResolution {
	resolution := ContradictionResolution{
		Results: contradictionUniqueNodes(results),
		Bundles: make([]ContradictionBundle, 0),
	}

	resultSet := make(map[NodeRef]struct{}, len(resolution.Results))
	for _, node := range resolution.Results {
		resultSet[node] = struct{}{}
	}
	// seedSet is frozen before expansion: matching against the growing
	// resultSet would let one contradiction drag in claims about a node the
	// caller never asked for.
	seedSet := make(map[NodeRef]struct{}, len(resultSet))
	for node := range resultSet {
		seedSet[node] = struct{}{}
	}

	active := make([]ClassedSemanticEdge, 0, len(edges))
	for _, edge := range edges {
		if !authorityClaimActive(edge, RelationContradicts) {
			continue
		}
		if _, fromIncluded := seedSet[edge.From]; !fromIncluded {
			if _, toIncluded := seedSet[edge.To]; !toIncluded {
				continue
			}
		}

		active = append(active, authorityCloneEdge(edge))
		if _, ok := resultSet[edge.From]; !ok {
			resolution.Results = append(resolution.Results, edge.From)
			resultSet[edge.From] = struct{}{}
		}
		if _, ok := resultSet[edge.To]; !ok {
			resolution.Results = append(resolution.Results, edge.To)
			resultSet[edge.To] = struct{}{}
		}
	}

	sort.SliceStable(active, func(left, right int) bool {
		return contradictionSortKey(active[left]) < contradictionSortKey(active[right])
	})
	for _, edge := range active {
		resolution.Bundles = append(resolution.Bundles, contradictionBundle(edge))
	}
	return resolution
}

// BuildContradictionBundles is the bundle-only form for callers that have
// already expanded their result set. It still requires one result endpoint so
// unrelated contradiction claims cannot leak into an output.
func BuildContradictionBundles(results []NodeRef, edges []ClassedSemanticEdge) []ContradictionBundle {
	return ResolveContradictionResults(results, edges).Bundles
}

func contradictionBundle(edge ClassedSemanticEdge) ContradictionBundle {
	return ContradictionBundle{
		Sides: contradictionSortedSides(edge.From, edge.To),
		// No subject: contradicts is symmetric, so naming one side as the
		// receipt's subject would assert a precedence the claim does not make.
		Receipt: newAuthorityReceipt(
			AuthorityActionConflictBundle,
			nil,
			"bundled",
			"both sides are presented together; neither claim is removed, preferred or ranked",
			[]ClassedSemanticEdge{edge},
		),
	}
}

func contradictionUniqueNodes(nodes []NodeRef) []NodeRef {
	if nodes == nil {
		return nil
	}
	unique := make([]NodeRef, 0, len(nodes))
	seen := make(map[NodeRef]struct{}, len(nodes))
	for _, node := range nodes {
		if _, ok := seen[node]; ok {
			continue
		}
		seen[node] = struct{}{}
		unique = append(unique, node)
	}
	return unique
}

// contradictionSortedSides orders the pair by node identity alone. Contradicts
// is a symmetric relation, so the authored From/To order carries no meaning
// and must not survive into the presentation.
func contradictionSortedSides(from, to NodeRef) [2]NodeRef {
	if to.String() < from.String() {
		return [2]NodeRef{to, from}
	}
	return [2]NodeRef{from, to}
}

// contradictionSortKey orders bundles by the symmetric pair first, so two
// claims about the same pair stay adjacent regardless of which way round each
// one was authored. The shared claim key breaks the remaining ties.
func contradictionSortKey(edge ClassedSemanticEdge) string {
	sides := contradictionSortedSides(edge.From, edge.To)
	return sides[0].String() + "\x00" + sides[1].String() + "\x00" + authorityEdgeSortKey(edge)
}
