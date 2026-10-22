// ported from gormlin-app internal/palace/authority_stage.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Named split of authority_projection.go at a function boundary for CLAUDE.md's
// 300-line bound: this file carries the derived exclusion that stage 2 consults and
// the collapse-outcome probe the audit reports, and authority_projection.go carries
// the Projection implementation itself. Same header, same divergences: see
// authority_projection.go.
package palace

import "context"

// ExcludedMemoryIDs is stage 2's derived exclusion, consulted only under
// authority intent current (recall.go's RecallAuthorityExclusion). It rebuilds
// per call from the claims snapshot the caller already holds — ruling 10's
// per-call rebuild for a filtered pool — so the exclusion the arms run under and
// the authority stage that runs after them read exactly one graph. It never
// writes Memory.IsArchived.
func (p *AuthorityProjection) ExcludedMemoryIDs(ctx context.Context, database string, claims []ClassedSemanticEdge) (map[int64]struct{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return authorityExcludedIDs(ctx, database, claims)
}

// authorityExcludedIDs maps the derived exclusion view's excluded NodeRefs back
// to this database's memory ids. A node minted elsewhere is not a local memory
// and is skipped rather than coerced. An excluded id whose memory no longer
// exists in the snapshot is still reported: a claim naming a deleted memory is an
// audit finding, never a reason to un-exclude a live row.
func authorityExcludedIDs(ctx context.Context, database string, claims []ClassedSemanticEdge) (map[int64]struct{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	projection := NewAuthorityExclusionProjectionFromClassed(claims)
	excluded := make(map[int64]struct{})
	for _, node := range projection.ExcludedNodes() {
		id, ok := authorityMemoryForNode(database, node)
		if !ok {
			continue
		}
		excluded[id] = struct{}{}
	}
	return excluded, nil
}

// authorityCollapseOutcome reports whether duplicate collapse can resolve this
// Generation's duplicate_of claims at all: ok, fork or cycle. It is the audit's
// collapse=<ok|fork|cycle> field and the stage's best-effort warning, computed
// once per rebuild over the claim nodes rather than per recall call.
func authorityCollapseOutcome(claims []ClassedSemanticEdge) (outcome, cause string) {
	nodes := make(map[NodeRef]struct{})
	for _, claim := range claims {
		if claim.Class != EdgeClassSemantic || claim.RelationType != RelationDuplicateOf {
			continue
		}
		nodes[claim.From] = struct{}{}
		nodes[claim.To] = struct{}{}
	}
	if len(nodes) == 0 {
		return "ok", ""
	}
	candidates := make([]DuplicateCandidate, 0, len(nodes))
	for _, node := range dupSortedNodes(nodes) {
		candidates = append(candidates, DuplicateCandidate{Node: node})
	}
	if _, err := CollapseDuplicateResults(candidates, claims); err != nil {
		return authorityCollapseFailure(err)
	}
	return "ok", ""
}
