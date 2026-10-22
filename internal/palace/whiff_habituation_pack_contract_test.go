// ported from gormlin-app internal/palace/whiff_habituation_pack_contract_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; every case exercises WhiffHabituationStage and
// WhiffPackStage/PackWhiffPayload, both ported with no Engine/View/Store
// dependency.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates.
package palace

import (
	"strings"
	"testing"
)

func TestWhiff_HabituationSuppressesUnchangedRepeat(t *testing.T) {
	candidate := whiffContractCandidate(101, "retrieval subject", "retrieval body")
	stage := NewWhiffHabituationStage("same-prompt-shape")

	first := stage.EvaluateWithContext("same-prompt-shape", "evidence-v1", &candidate)
	if !first.Admit || first.Reason != WhiffReasonAdmittedThreshold {
		t.Fatalf("first evaluation = %+v, want threshold admission", first)
	}

	repeat := stage.EvaluateWithContext("same-prompt-shape", "evidence-v1", &candidate)
	if repeat.Admit || repeat.Reason != WhiffReasonHabituated {
		t.Fatalf("unchanged repeat = %+v, want habituated suppression", repeat)
	}

	// Paired positive control: only the evidence changes, which is a
	// load-bearing signal and must make the otherwise identical candidate
	// eligible again.
	changedEvidence := stage.EvaluateWithContext("same-prompt-shape", "evidence-v2", &candidate)
	if !changedEvidence.Admit || changedEvidence.Reason != WhiffReasonAdmittedThreshold {
		t.Fatalf("changed-evidence control = %+v, want a fresh admission", changedEvidence)
	}
}

func TestWhiff_ShowsAtMostFiveHits(t *testing.T) {
	if WhiffMaxHits != 5 {
		t.Fatalf("WhiffMaxHits = %d, want operator-mandated ceiling 5", WhiffMaxHits)
	}

	candidates := make([]WhiffCandidate, WhiffMaxHits+2)
	for i := range candidates {
		candidates[i] = whiffContractCandidate(int64(200+i), "subject-"+string(rune('a'+i)), "body-"+string(rune('a'+i)))
	}

	payload := PackWhiffPayload(candidates)
	if len(payload.Hits) > 5 {
		t.Fatalf("rendered hit count = %d, want at most 5", len(payload.Hits))
	}
	if len(payload.Hits) != WhiffMaxHits {
		t.Fatalf("rendered hit count = %d, want all five qualified slots filled", len(payload.Hits))
	}
	for i, hit := range payload.Hits {
		if hit.MemoryID != candidates[i].MemoryID {
			t.Errorf("hit[%d].MemoryID = %d, want caller-order candidate %d", i, hit.MemoryID, candidates[i].MemoryID)
		}
	}
}

func TestWhiff_TruncationIsReportedNotSilent(t *testing.T) {
	candidates := make([]WhiffCandidate, WhiffMaxHits+1)
	for i := range candidates {
		candidates[i] = whiffContractCandidate(int64(300+i), "quota-subject-"+string(rune('a'+i)), "quota-body")
	}

	payload := PackWhiffPayload(candidates)
	if len(payload.Hits) != WhiffMaxHits {
		t.Fatalf("rendered hit count = %d, want %d", len(payload.Hits), WhiffMaxHits)
	}
	if !payload.Truncated {
		t.Fatal("Truncated = false after a sixth qualified candidate was omitted")
	}
	if payload.TruncatedCount != 1 {
		t.Fatalf("TruncatedCount = %d, want one omitted qualified hit", payload.TruncatedCount)
	}

	// The paired positive control uses the same sixth candidate on a fresh
	// stage: the one changed load-bearing signal is prior quota consumption,
	// and without it that candidate must be admitted.
	fresh := NewWhiffPackStage()
	control := fresh.Evaluate(&candidates[WhiffMaxHits])
	if !control.Admit || control.Reason != WhiffReasonAdmittedThreshold {
		t.Fatalf("fresh-stage control = %+v, want admission", control)
	}

	// A sixth candidate that no longer clears the admission floor is not a
	// qualified omission and therefore must not produce a truncation report.
	belowThreshold := append([]WhiffCandidate(nil), candidates...)
	belowThreshold[WhiffMaxHits].Score = WhiffAdmissionThreshold() - 0.01
	complete := PackWhiffPayload(belowThreshold)
	if complete.Truncated || complete.TruncatedCount != 0 {
		t.Fatalf("below-threshold control = %+v, want no truncation", complete)
	}
}

func TestWhiff_PayloadInvitesGraphWalk(t *testing.T) {
	candidate := whiffContractCandidate(401, "graph seed subject", "graph seed body")
	payload := PackWhiffPayload([]WhiffCandidate{candidate})
	if !payload.GraphWalkInvite {
		t.Fatalf("GraphWalkInvite = %v, want true for a payload with a rendered hit", payload.GraphWalkInvite)
	}

	if empty := PackWhiffPayload(nil); empty.GraphWalkInvite {
		t.Fatal("GraphWalkInvite = true for an empty payload with no graph seed")
	}
}

func TestWhiff_EachHitCarriesSubjectAndSnippet(t *testing.T) {
	shortBody := "short body stays intact"
	longBody := strings.Repeat("long-body-α ", 40)
	candidates := []WhiffCandidate{
		whiffContractCandidate(501, "subject alpha", shortBody),
		whiffContractCandidate(502, "subject beta", longBody),
	}

	payload := PackWhiffPayload(candidates)
	if len(payload.Hits) != len(candidates) {
		t.Fatalf("rendered hit count = %d, want %d", len(payload.Hits), len(candidates))
	}
	for i, candidate := range candidates {
		hit := payload.Hits[i]
		if hit.Subject != candidate.Subject {
			t.Errorf("hit[%d].Subject = %q, want %q", i, hit.Subject, candidate.Subject)
		}
		if hit.Snippet == "" {
			t.Errorf("hit[%d].Snippet is empty for body %q", i, candidate.Body)
		}
	}

	if payload.Hits[0].Snippet != shortBody {
		t.Fatalf("short-body snippet = %q, want %q", payload.Hits[0].Snippet, shortBody)
	}
	longHit := payload.Hits[1]
	if !strings.HasPrefix(longHit.Snippet, "long-body-α") || !strings.HasSuffix(longHit.Snippet, "…") {
		t.Fatalf("long-body snippet = %q, want bounded body prefix with ellipsis", longHit.Snippet)
	}
	if got := len([]rune(longHit.Snippet)); got > whiffBodySnippetMaxRunes+1 {
		t.Fatalf("long-body snippet rune count = %d, want at most %d", got, whiffBodySnippetMaxRunes+1)
	}
	if strings.Contains(longHit.Snippet, "subject beta") {
		t.Fatal("long-body snippet contains the subject instead of body context")
	}
}

func whiffContractCandidate(memoryID int64, subject, body string) WhiffCandidate {
	return WhiffCandidate{
		Database: "prime",
		MemoryID: memoryID,
		Subject:  subject,
		Body:     body,
		Score:    WhiffAdmissionThreshold() + 0.01,
	}
}
