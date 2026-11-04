// ported from gormlin-app internal/palace/authority_stage.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Named split of the quarry's 347-line authority_stage.go for the 300-line bound:
// this file carries the collapse stage, the intent resolution and the write-fork
// findings; authority_stage.go carries the stage itself; authority_projection.go
// carries the projection half. All three carry the same header, as the port
// manifest's split rule requires. The split is by named stage, not by line count.
//
// seam adaptation: authorityCollapse takes the database name as an argument
// instead of reading e.Name, and works over []FusedCandidate instead of
// []SearchResult; it holds no Store lock. The logger is the projection's, so a
// warning carries the same module/op fields as the rest of the stage instead of
// going to the process default.
//
// divergences:
//   - authorityClaims/authorityClaimFromEdge are not in this split: the claim
//     adaptation is GraphAndAuthorityClaims over View.EachEdge
//     (recall_graph_stage_claims.go), stated in authority_projection.go's header.
//   - AuthorityWriteForkFindings is ADDITIONAL to the quarry file: ruling 33 and
//     contradiction 2 leave write-fork EMISSION with palace-graph-mutation.v1.md
//     and give this owner the detection, which v1 reports through the maintenance
//     audit only (palace-authority-maintenance.v1.md, "v1 only reports the fork
//     condition through audit"). It reuses authority_write_collision.go's
//     vocabulary rather than inventing a finding type.
package palace

import (
	"errors"
	"log/slog"
	"sort"
)

// authorityIntentOrDefault resolves the caller's explicit authority intent. The
// unset value is the UNFORCED DEFAULT: a caller that says nothing gets the
// current authority view, which is what makes "current" the shipping behavior
// without any entry point having to opt in. An unrecognized value is not silently
// honored and not fatal either — it degrades to the current view and says so,
// because a typo'd intent must not quietly hand a caller the historical corpus.
func authorityIntentOrDefault(db string, intent AuthorityIntent) AuthorityIntent {
	if intent == "" {
		return DefaultAuthorityIntent
	}
	if err := intent.Validate(); err != nil {
		slog.Warn("palace: unknown authority intent — using the current view",
			"module", "palace", "op", "authority_stage", "db", db,
			"intent", string(intent), "cause", err.Error())
		return DefaultAuthorityIntent
	}
	return intent
}

// authorityCollapse applies duplicate collapse to the gated result set and
// returns the surviving results, the collapse receipt for each survivor that
// actually absorbed something, and the warning a best-effort skip carries.
//
// BEST EFFORT, DELIBERATELY. A duplicate_of fork or cycle is a graph-authoring
// problem, not a retrieval failure: the honest answer is the uncollapsed result
// set plus a warning, not an empty recall. Data-safety this is not — no memory is
// written, and every node stays addressable by its own id either way.
func (p *AuthorityProjection) authorityCollapse(db string, results []FusedCandidate,
	candidates []DuplicateCandidate, claims []ClassedSemanticEdge) ([]FusedCandidate, map[int]AuthorityReceipt, string) {
	receipts := make(map[int]AuthorityReceipt)

	view, err := CollapseDuplicateResults(candidates, claims)
	if err != nil {
		_, cause := authorityCollapseFailure(err)
		p.log.Warn("palace duplicate collapse skipped — results presented uncollapsed",
			"module", "palace", "effect", "duplicate results are not merged", "op", "authority_stage", "db", db, "outcome", "uncollapsed", "cause", cause)
		return results, receipts, cause
	}

	kept := make([]FusedCandidate, 0, len(view.Results))
	for _, collapsed := range view.Results {
		index, ok := collapsed.Result.(int)
		if !ok || index < 0 || index >= len(results) {
			continue
		}
		kept = append(kept, results[index])
		if len(collapsed.Receipt.Nodes) > 0 {
			receipts[len(kept)-1] = collapsed.Receipt
		}
	}
	return kept, receipts, ""
}

// authorityCollapseFailure maps a collapse error to the audit's
// collapse=<ok|fork|cycle> value and the stage's cause token. Both come from the
// two sentinel errors authority_duplicates.go declares, so a caller never parses
// an error string.
func authorityCollapseFailure(err error) (outcome, cause string) {
	switch {
	case err == nil:
		return "ok", ""
	case errors.Is(err, ErrDuplicateCollapseFork):
		return "fork", "duplicate_of_fork"
	case errors.Is(err, ErrDuplicateCollapseCycle):
		return "cycle", "duplicate_of_cycle"
	default:
		return "fork", "duplicate_collapse_refused"
	}
}

// authorityStageOutcome is the stage's outcome token: ok, or uncollapsed when a
// best-effort collapse skip produced a warning.
func authorityStageOutcome(warning string) string {
	if warning == "" {
		return "ok"
	}
	return "uncollapsed"
}

// authorityIsOwnHead reports whether node is its own single canonical head, which
// is ResolveCanonicalHeads' answer for a node nothing supersedes.
func authorityIsOwnHead(heads []NodeRef, node NodeRef) bool {
	return len(heads) == 1 && heads[0] == node
}

// AuthorityWriteForkFindings reports every source node carrying more than one
// active exclusionary claim of the same relation type — the write-fork condition
// palace-graph-mutation.v1.md refuses or notices on the write path and this
// contract reports through audit in v1. Order is by subject NodeRef, presentation
// only; no branch is selected.
func AuthorityWriteForkFindings(claims []ClassedSemanticEdge) []AuthorityReceipt {
	type forkKey struct {
		source   NodeRef
		relation string
	}
	branches := make(map[forkKey][]ClassedSemanticEdge)
	for _, claim := range claims {
		if claim.Class != EdgeClassSemantic || claim.Retracted {
			continue
		}
		definition, err := LookupRelationType(claim.RelationType)
		if err != nil || definition.Status != RelationStatusActive ||
			definition.Classification != RelationClassificationExclusionary {
			continue
		}
		key := forkKey{source: claim.From, relation: claim.RelationType}
		branches[key] = append(branches[key], authorityCloneEdge(claim))
	}

	findings := make([]AuthorityReceipt, 0)
	for key, rows := range branches {
		targets := make(map[NodeRef]struct{}, len(rows))
		for _, row := range rows {
			targets[row.To] = struct{}{}
		}
		if len(targets) < 2 {
			continue
		}
		authoritySortEdges(rows)
		findings = append(findings, NewWriteForkReceipt(key.source, rows))
	}
	authoritySortReceipts(findings)
	return findings
}

// authoritySortReceipts orders receipts by subject then by their first claim's
// shared total key, so a findings page is stable across rebuilds. A receipt with
// no subject (a symmetric contradiction) sorts before every subjected one rather
// than being given an invented subject.
func authoritySortReceipts(receipts []AuthorityReceipt) {
	sort.SliceStable(receipts, func(i, j int) bool {
		left, right := receipts[i], receipts[j]
		leftSubject, leftOK := left.SubjectNode()
		rightSubject, rightOK := right.SubjectNode()
		if leftOK != rightOK {
			return !leftOK
		}
		if leftOK && leftSubject != rightSubject {
			return leftSubject.String() < rightSubject.String()
		}
		return authorityFirstClaimKey(left) < authorityFirstClaimKey(right)
	})
}

func authorityFirstClaimKey(receipt AuthorityReceipt) string {
	if len(receipt.Edges) == 0 {
		return ""
	}
	return authorityEdgeSortKey(receipt.Edges[0])
}
