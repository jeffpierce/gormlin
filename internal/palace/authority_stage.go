// ported from the earlier implementation.
// ported 2026-09-21
// Post-gate stage half of the earlier authority stage, split for the 300-line
// bound across authority_stage.go (this file: the stage, its per-result output and
// the head receipt) and authority_stage_collapse.go (collapse, intent and the
// fork findings), because they split a 347-line
// earlier file. authority_projection.go is the projection half; all three carry
// this header.
//
// WHERE IT RUNS, AND WHY THERE. Program law for stage ordering is unchanged from
// the earlier implementation:
//
//  1. the exclusion projection filters the CANDIDATE POOL, before any arm runs,
//     so an excluded document never consumes a result slot and never reaches the
//     relevance gate at all;
//  2. every other authority projection — head resolution, duplicate collapse,
//     amendment and conflict bundles, receipts — runs AFTER the flat relevance
//     gate and BEFORE output.
//
// (1) is AuthorityProjection.ExcludedMemoryIDs, consulted by recall_stages.go's
// stage 2. (2) is this file, reached through recall.go's RecallAuthorityStage at
// stage 7.
//
// NO RANKING CHANGES. Nothing in this file reads or writes a score, and nothing
// reorders a result set. Exclusion removes documents from the pool and collapse
// presents two results as one; those are structural, and they are the only shape
// changes the stage may make. Heads compete on merit.
//
// seam adaptation: the earlier method on *Engine over []SearchResult becomes a
// free method on *AuthorityProjection over recall.go's RecallAuthorityInput /
// RecallAuthorityOutput — []FusedCandidate plus the pool the arms ran over — so
// the stage takes the database name and the claim snapshot as arguments and holds
// no Store lock. result.Memory == nil
// becomes "the id is absent from the pool", which is the same fact in this shape.
// SearchResult.Authority has no counterpart here (the seam carries an opaque
// per-item AuthorityBundle instead), so the ResultAuthority value is JSON-encoded
// into RecallAuthorityOutput.Bundles keyed by memory id rather than attached to a
// result struct; nothing outside internal/palace is handed a View, Generation or
// claim value that way.
//
// divergences:
//   - THE LEGACY SCORER IS NOT PORTED AT ALL. The earlier code deliberately left
//     recallLocked (the rollback control arm, RecallOptions.Scorer) unwired to this
//     stage; Gormlin has one recall pipeline and no control arm, so there is no second
//     path to keep comparable and the note is recorded rather than implemented.
//
// Test not carried: authority_stage_test.go and
// authority_supersession_contracts_test.go build fixtures on a locked earlier
// *Engine (NewNamed/e.Set/e.Link) and call e.applyAuthorityStage — not carried,
// covered by authority_stage_value_test.go, which asserts the same collapse,
// head, amendment, conflict, receipt and no-reorder rules at value level against
// ApplyRecallAuthority. Never deleted from the earlier code.
package palace

import (
	"context"
	"encoding/json"
)

// ResultAuthority is the authority stage's per-result output. It is carried in
// the seam's opaque per-item bundle and never consulted by ranking.
//
// Heads is populated only when the result is NOT its own canonical head — that
// is, only when an active supersedes claim points at it, which under the current
// intent cannot happen because such a result was excluded from the pool. Under
// the historical intent it is the reachable lineage answer.
//
// Amendments are the source nodes of the active amends claims that point at this
// result; Conflicts are the neutral contradiction bundles naming it. Neither
// removes, reorders, or adjudicates anything.
//
// Lineage is walked only under the historical intent, where reaching superseded
// state is the point of the query.
//
// Receipts is the audit stream for every action above, in the order the stage
// applied them.
type ResultAuthority struct {
	Intent     AuthorityIntent       `json:"intent"`
	Heads      []NodeRef             `json:"heads,omitempty"`
	Amendments []NodeRef             `json:"amendments,omitempty"`
	Conflicts  []ContradictionBundle `json:"conflicts,omitempty"`
	Lineage    *LineageWalk          `json:"lineage,omitempty"`
	Receipts   []AuthorityReceipt    `json:"receipts,omitempty"`
}

var _ RecallAuthorityStage = (*AuthorityProjection)(nil)

// ApplyRecallAuthority runs the post-gate authority projections over one gated,
// ordered result set and returns the set the caller should output. in.Results is
// not mutated: when the stage has anything to say it returns a fresh slice, and
// when it does not it returns the input unchanged.
//
// in.Claims is the same snapshot the exclusion projection was built from, so both
// halves of the stage see exactly one graph.
func (p *AuthorityProjection) ApplyRecallAuthority(ctx context.Context, in RecallAuthorityInput) (RecallAuthorityOutput, error) {
	if err := ctx.Err(); err != nil {
		return RecallAuthorityOutput{}, err
	}
	out := RecallAuthorityOutput{Results: in.Results}
	if len(in.Results) == 0 || len(in.Claims) == 0 {
		// No authored authority claims: nothing to resolve, collapse or explain,
		// and the result set must come out byte-identical.
		return out, nil
	}
	intent := authorityIntentOrDefault(in.Database, in.Intent)

	candidates := make([]DuplicateCandidate, 0, len(in.Results))
	for index, result := range in.Results {
		if _, ok := in.Pool[result.ID]; !ok {
			// A result with no memory cannot be given a node identity, and
			// silently dropping it in the collapse reconstruction below would be
			// worse than skipping the whole stage for this call.
			p.log.Debug("palace authority stage skipped", "module", "palace", "op", "authority_stage",
				"db", in.Database, "index", index, "cause", "result_without_memory")
			return out, nil
		}
		candidates = append(candidates, DuplicateCandidate{
			Node:   authorityNodeForMemory(in.Database, result.ID),
			Result: index,
		})
	}

	kept, collapseReceipts, warning := p.authorityCollapse(in.Database, in.Results, candidates, in.Claims)
	out.Warning = warning
	out.Collapsed = len(collapseReceipts)

	nodes := make([]NodeRef, len(kept))
	for index, result := range kept {
		nodes[index] = authorityNodeForMemory(in.Database, result.ID)
	}

	// Bundle-only form for contradictions: ResolveContradictionResults would also
	// APPEND each counterpart to the result set, and adding documents the
	// retrieval arms never produced is a shape change the stage is not authorized
	// to make. The claims are surfaced; the pair is not injected.
	conflictsByNode := make(map[NodeRef][]ContradictionBundle)
	for _, bundle := range BuildContradictionBundles(nodes, in.Claims) {
		for _, side := range bundle.Sides {
			conflictsByNode[side] = append(conflictsByNode[side], bundle)
		}
	}
	amendments := BundleAmendments(nodes, in.Claims)

	out.Results = kept
	out.Bundles = make(map[int64][]byte, len(kept))
	unencoded := 0
	for index := range kept {
		node := nodes[index]
		authority := ResultAuthority{Intent: intent}

		if receipt, collapsed := collapseReceipts[index]; collapsed {
			authority.Receipts = append(authority.Receipts, receipt)
		}

		if heads := authoritySortNodes(ResolveCanonicalHeads(node, in.Claims)); !authorityIsOwnHead(heads, node) {
			authority.Heads = heads
			authority.Receipts = append(authority.Receipts, authorityHeadReceipt(node, heads, in.Claims))
			out.Heads++
		}

		if index < len(amendments) && len(amendments[index].Amendments) > 0 {
			authority.Amendments = amendments[index].Amendments
			authority.Receipts = append(authority.Receipts, amendments[index].Receipts...)
			out.Amendments += len(amendments[index].Amendments)
		}

		for _, bundle := range conflictsByNode[node] {
			authority.Conflicts = append(authority.Conflicts, bundle)
			authority.Receipts = append(authority.Receipts, bundle.Receipt)
			out.Conflicts++
		}

		if intent == AuthorityIntentHistorical {
			walk := WalkLineage(node, in.Claims)
			if len(walk.Predecessors) > 0 || len(walk.Successors) > 0 {
				authority.Lineage = &walk
			}
		}

		if len(authority.Receipts) == 0 && authority.Lineage == nil {
			// Nothing authority-bearing touches this result. Leaving the bundle
			// absent keeps "the stage said nothing" distinguishable from "the
			// stage ran and found nothing to say".
			continue
		}
		out.Receipts += len(authority.Receipts)
		encoded, err := json.Marshal(authorityResultWire(authority))
		if err != nil {
			// A bundle that cannot be encoded is dropped for this one result
			// rather than failing the whole page: the result set, its order and
			// every score are already correct without it. Each is a DEBUG line;
			// the page's one WARN below counts them.
			p.log.Debug("palace authority bundle not encoded", "module", "palace", "op", "authority_stage",
				"db", in.Database, "id", kept[index].ID, "cause", "bundle_encode_failed")
			unencoded++
			continue
		}
		out.Bundles[kept[index].ID] = encoded
	}
	if unencoded > 0 {
		p.log.Warn("palace authority bundle not encoded", "module", "palace", "effect", "those results are returned without their authority bundle",
			"op", "authority_stage", "db", in.Database, "results", unencoded, "cause", "bundle_encode_failed")
	}

	p.log.Debug("palace authority stage applied", "module", "palace", "op", "authority_stage",
		"db", in.Database, "results_in", len(in.Results), "results_out", len(out.Results),
		"intent", string(intent), "collapsed", out.Collapsed, "heads", out.Heads,
		"amendments", out.Amendments, "conflicts", out.Conflicts, "receipts", out.Receipts,
		"outcome", authorityStageOutcome(warning), "cause", warning)
	return out, nil
}

// authorityHeadReceipt explains a superseded result. Its Edges are the direct
// active supersedes claims pointing at node — the ones that make it not a head —
// so the explanation is auditable without carrying the whole lineage.
func authorityHeadReceipt(node NodeRef, heads []NodeRef, claims []ClassedSemanticEdge) AuthorityReceipt {
	superseders := make([]ClassedSemanticEdge, 0, 1)
	for _, claim := range claims {
		if authorityClaimActive(claim, RelationSupersedes) && claim.To == node {
			superseders = append(superseders, claim)
		}
	}
	authoritySortEdges(superseders)

	subject := node
	receipt := newAuthorityReceipt(
		AuthorityActionHeadSelection,
		&subject,
		"superseded",
		"the result is superseded; its canonical heads are named and no score or rank was changed",
		superseders,
	)
	receipt.Nodes = append([]NodeRef(nil), heads...)
	return receipt
}
