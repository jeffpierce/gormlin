// ported from gormlin-app internal/palace/whiff_authority_contract_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Travels with whiff_authority.go and keeps every assertion, including both
// paired positive controls. Only the FIXTURE seam changed: the quarry built its
// claims by writing memories and edges into a live *Engine and reading
// e.authorityClaims(), which cannot compile against the projection seam, so the
// same typed ClassedSemanticEdge values are constructed directly here, exactly
// as authority_stage_value_test.go does for the authority stage. The three
// assertions — superseded-never-alone with its Applied threshold, a
// contradiction that collapses neither side, and a duplicate cluster that
// injects only the canonical record — are unchanged, and so is the negative /
// positive pairing that pins each one to one load-bearing change.
// divergences: R47 whiff admission belongs to palace-tool-face; recall consumes
// candidates. R35 nodes are minted through authorityNodeForMemory(database, id),
// so the fixture's claims and the stage's nodes share the one mapping.
package palace

import (
	"testing"
	"time"
)

const whiffAuthorityContractDB = "whiff-authority-contract"

func whiffAuthorityContractNode(id int64) NodeRef {
	return authorityNodeForMemory(whiffAuthorityContractDB, id)
}

// whiffAuthorityContractClaim is the quarry fixture's Engine.Link plus
// authorityClaims() reduced to the one value those two steps produced: an
// active, semantic, full-strength claim of relation from source to target.
func whiffAuthorityContractClaim(source, target int64, relation string) ClassedSemanticEdge {
	created := time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         whiffAuthorityContractNode(source),
			To:           whiffAuthorityContractNode(target),
			RelationType: relation,
			Provenance: Provenance{Source: ProvenanceSourceMigration,
				Actor: whiffAuthorityContractDB, CreatedAt: created},
			Confidence: 1,
			ValidFrom:  created,
		},
		Class: EdgeClassSemantic,
	}
}

func whiffAuthorityContractCandidate(id int64, score float64) WhiffCandidate {
	return WhiffCandidate{
		Database: whiffAuthorityContractDB,
		MemoryID: id,
		Subject:  "fixture",
		Body:     "fixture body",
		Score:    score,
	}
}

func whiffAuthorityContractDecisions(stage *AuthorityWhiffStage, candidates []WhiffCandidate) []WhiffDecision {
	decisions := make([]WhiffDecision, len(candidates))
	for i := range candidates {
		decisions[i] = stage.Evaluate(&candidates[i])
	}
	return decisions
}

func whiffAuthorityContractAdmittedIDs(candidates []WhiffCandidate, decisions []WhiffDecision) []int64 {
	ids := make([]int64, 0, len(candidates))
	for i, decision := range decisions {
		if decision.Admit {
			ids = append(ids, candidates[i].MemoryID)
		}
	}
	return ids
}

func whiffAuthorityContractContainsID(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func TestWhiff_SupersededMemoryNeverInjectedAlone(t *testing.T) {
	const old, head = int64(1), int64(2)
	claims := []ClassedSemanticEdge{whiffAuthorityContractClaim(head, old, RelationSupersedes)}
	if claims[0].From != whiffAuthorityContractNode(head) || claims[0].To != whiffAuthorityContractNode(old) {
		t.Fatalf("supersession claim = %s -> %s, want head -> old", claims[0].From, claims[0].To)
	}

	threshold := WhiffAdmissionThreshold()
	oldCandidate := whiffAuthorityContractCandidate(old, threshold)
	alone := NewAuthorityWhiffStage([]WhiffCandidate{oldCandidate}, claims)
	decision := alone.Evaluate(&oldCandidate)
	if decision.Admit || decision.Reason != WhiffReasonSupersededAlone {
		t.Fatalf("superseded-alone decision = %#v, want suppressed as %q", decision, WhiffReasonSupersededAlone)
	}
	if decision.Applied != threshold {
		t.Fatalf("superseded-alone Applied = %v, want threshold %v", decision.Applied, threshold)
	}

	// Paired positive control. The only load-bearing change is the canonical
	// head's score crossing the authority qualification floor; the active graph
	// claim and both candidate identities remain the same.
	cohort := []WhiffCandidate{
		oldCandidate,
		whiffAuthorityContractCandidate(head, threshold-1),
	}
	withoutQualifiedHead := NewAuthorityWhiffStage(cohort, claims)
	withoutHeadDecision := withoutQualifiedHead.Evaluate(&cohort[0])
	if withoutHeadDecision.Admit || withoutHeadDecision.Reason != WhiffReasonSupersededAlone {
		t.Fatalf("unqualified-head decision = %#v, want suppressed as %q", withoutHeadDecision, WhiffReasonSupersededAlone)
	}

	cohort[1].Score = threshold
	withQualifiedHead := NewAuthorityWhiffStage(cohort, claims)
	positiveDecisions := whiffAuthorityContractDecisions(withQualifiedHead, cohort)
	if !positiveDecisions[0].Admit || !positiveDecisions[1].Admit {
		t.Fatalf("qualified-head decisions = %#v, want both candidates admitted", positiveDecisions)
	}
}

func TestWhiff_ContradictionNotSilentlyCollapsed(t *testing.T) {
	const left, right = int64(1), int64(2)
	claims := []ClassedSemanticEdge{whiffAuthorityContractClaim(left, right, RelationContradicts)}
	if claims[0].From != whiffAuthorityContractNode(left) || claims[0].To != whiffAuthorityContractNode(right) {
		t.Fatalf("contradiction claim = %s -> %s, want both fixture sides", claims[0].From, claims[0].To)
	}

	candidates := []WhiffCandidate{
		whiffAuthorityContractCandidate(left, 1),
		whiffAuthorityContractCandidate(right, 1),
	}
	decisions := whiffAuthorityContractDecisions(NewAuthorityWhiffStage(candidates, claims), candidates)
	for i, decision := range decisions {
		if !decision.Admit {
			t.Errorf("contradiction candidate[%d] decision = %#v, want admitted; contradiction is annotative", i, decision)
		}
	}
	ids := whiffAuthorityContractAdmittedIDs(candidates, decisions)
	if len(ids) != 2 || !whiffAuthorityContractContainsID(ids, left) || !whiffAuthorityContractContainsID(ids, right) {
		t.Fatalf("admitted contradiction ids = %v, want both %d and %d", ids, left, right)
	}
}

func TestWhiff_DuplicateClusterInjectsOneCanonicalRecord(t *testing.T) {
	const duplicateA, duplicateB, canonical = int64(1), int64(2), int64(3)
	claims := []ClassedSemanticEdge{
		whiffAuthorityContractClaim(duplicateA, canonical, RelationDuplicateOf),
		whiffAuthorityContractClaim(duplicateB, canonical, RelationDuplicateOf),
	}

	candidates := []WhiffCandidate{
		whiffAuthorityContractCandidate(duplicateA, 1),
		whiffAuthorityContractCandidate(duplicateB, 1),
		whiffAuthorityContractCandidate(canonical, 1),
	}
	decisions := whiffAuthorityContractDecisions(NewAuthorityWhiffStage(candidates, claims), candidates)
	for i, decision := range decisions[:2] {
		if decision.Admit || decision.Reason != WhiffReasonDuplicateCollapsed {
			t.Errorf("duplicate candidate[%d] decision = %#v, want suppressed as %q", i, decision, WhiffReasonDuplicateCollapsed)
		}
	}
	if !decisions[2].Admit {
		t.Fatalf("canonical decision = %#v, want admitted", decisions[2])
	}
	ids := whiffAuthorityContractAdmittedIDs(candidates, decisions)
	if len(ids) != 1 || ids[0] != canonical {
		t.Fatalf("admitted duplicate-cluster ids = %v, want only canonical %d", ids, canonical)
	}

	// Paired positive control. Removing exactly one active duplicate_of claim
	// makes duplicateA independent; the remaining duplicateB -> canonical claim
	// and the candidate cohort are unchanged. The quarry spent an Engine.Unlink
	// on this; over values it is the same one claim dropped from the snapshot.
	positiveClaims := claims[1:]
	positiveDecisions := whiffAuthorityContractDecisions(NewAuthorityWhiffStage(candidates, positiveClaims), candidates)
	if !positiveDecisions[0].Admit {
		t.Fatalf("duplicateA positive-control decision = %#v, want admitted after its one claim was removed", positiveDecisions[0])
	}
	positiveIDs := whiffAuthorityContractAdmittedIDs(candidates, positiveDecisions)
	if len(positiveIDs) != 2 || !whiffAuthorityContractContainsID(positiveIDs, duplicateA) || !whiffAuthorityContractContainsID(positiveIDs, canonical) {
		t.Fatalf("positive-control admitted ids = %v, want independent %d and canonical %d", positiveIDs, duplicateA, canonical)
	}
}
