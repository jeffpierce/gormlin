package palace

import (
	"context"
	"testing"
)

// Exercise the candidate gate chain and packer with synthetic recall results.
// This does not call a provider or substitute for a full retrieval witness.
func TestWhiffUniqueLeaderFlowAndTieRecovery(t *testing.T) {
	denyWhiffFixtureNetwork(t)
	pipeline := NewWhiffPipeline(WhiffPipelineConfig{})
	pipeline.Habituation = NewWhiffHabituationStage()
	cohort := []WhiffCandidate{
		{Database: "fixture", MemoryID: 1, Subject: "dense one", Body: "first", Arm: WhiffArmDense, Score: 0.9},
		{Database: "fixture", MemoryID: 2, Subject: "dense two", Body: "second", Arm: WhiffArmDense, Score: 0.9},
		{Database: "fixture", MemoryID: 3, Subject: "lexical", Body: "third", Arm: WhiffArmLexical, Score: 1.2},
		{Database: "fixture", MemoryID: 4, Subject: "anchor", Body: "fourth", Arm: WhiffArmAnchor, ExactAnchor: true},
	}
	run := pipeline.newRun(context.Background(), &WhiffObservation{}, "", "same prompt shape")
	defer run.release()
	margin := NewWhiffMarginStage(cohort)
	authority := NewAuthorityWhiffStage(cohort, nil)
	var admitted []WhiffCandidate
	for i := range cohort {
		if run.evaluate(&cohort[i], margin, authority) {
			admitted = append(admitted, cohort[i])
		}
	}
	first := PackWhiffPayload(admitted)
	if len(first.Hits) != 2 || first.Hits[0].MemoryID != 3 || first.Hits[1].MemoryID != 4 {
		t.Fatalf("tied dense arm should not suppress lexical or anchor: %+v", first.Hits)
	}
	// The tied dense candidates were never shown or habituated. On a later
	// retrieval one becomes a distinct leader and must reach the packed result.
	cohort[0].Score = 0.91
	next := pipeline.newRun(context.Background(), &WhiffObservation{}, "", "same prompt shape")
	defer next.release()
	if !next.evaluate(&cohort[0], NewWhiffMarginStage(cohort), NewAuthorityWhiffStage(cohort, nil)) {
		t.Fatalf("distinct dense leader did not recover through the candidate gates: %+v", next.candidate)
	}
	recovered := PackWhiffPayload([]WhiffCandidate{cohort[0]})
	if len(recovered.Hits) != 1 || recovered.Hits[0].MemoryID != 1 || recovered.Hits[0].Arm != WhiffArmDense {
		t.Fatalf("recovered packed hit = %+v", recovered.Hits)
	}
}

func TestWhiffPolicyKeepsRecallDisjointArmAmbiguity(t *testing.T) {
	denyWhiffFixtureNetwork(t)
	dense := fusedRelevanceCandidate(21, 0.90, 0, 0)
	lexical := fusedRelevanceCandidate(22, 0, RelevanceBM25FFloor, 0)
	result := GateFusedCandidates([]FusedCandidate{dense, lexical})
	if len(result.Candidates) != 0 || result.ReasonCode != RelevanceReasonRejectedAmbiguous {
		t.Fatalf("disjoint strong recall arms must remain ambiguous: %+v", result)
	}
}

func TestWhiffUniqueLeaderStillHonorsAuthorityAndQuota(t *testing.T) {
	denyWhiffFixtureNetwork(t)
	cohort := []WhiffCandidate{
		{Database: whiffAuthorityContractDB, MemoryID: 1, Subject: "old", Arm: WhiffArmDense, Score: 0.95},
		{Database: whiffAuthorityContractDB, MemoryID: 3, Subject: "other", Arm: WhiffArmDense, Score: 0.90},
	}
	claims := []ClassedSemanticEdge{whiffAuthorityContractClaim(2, 1, RelationSupersedes)}
	run := NewWhiffPipeline(WhiffPipelineConfig{}).newRun(context.Background(), &WhiffObservation{}, "", "prompt")
	defer run.release()
	if run.evaluate(&cohort[0], NewWhiffMarginStage(cohort), NewAuthorityWhiffStage(cohort, claims)) {
		t.Fatal("a unique leader cannot bypass an absent supersession head")
	}
	found := false
	for _, decision := range run.candidate {
		found = found || decision.Reason == WhiffReasonSupersededAlone
	}
	if !found {
		t.Fatalf("missing authority suppression: %+v", run.candidate)
	}

	anchors := make([]WhiffCandidate, WhiffMaxHits+1)
	for i := range anchors {
		anchors[i] = WhiffCandidate{Database: "fixture", MemoryID: int64(i + 1), ExactAnchor: true, Arm: WhiffArmAnchor}
	}
	payload := PackWhiffPayload(anchors)
	if len(payload.Hits) != WhiffMaxHits || !payload.Truncated || payload.TruncatedCount != 1 {
		t.Fatalf("quota not retained: %+v", payload)
	}
}
