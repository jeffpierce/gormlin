package palace

// whiff_arm_evidence_test.go — W-native; no quarry provenance. The quarry had no
// equivalent, because the behaviour under test did not exist there: its pipeline
// fed RecallMany's fused score into a cosine floor, so its own
// TestWhiffPipeline_ExactAnchorFiresBelowTheScoreFloor asserts that only the
// anchor path ever fired and calls that "the whole point".
//
// What is asserted here is rulings 55 and 57, at the value level where they are
// decided (whiff_arm_evidence.go plus the pack stage that reads its output):
//
//  1. a LEXICAL-ONLY candidate — one recall's gate accepted by
//     passed_bm25f_floor, carrying no cosine at all — is ADMITTED, where the
//     replaced fail-closed branch scored it 0 and silenced it (R55);
//  2. ORDER comes from the arm's own gate-normalised score, so the margin gate
//     ranks a lexical candidate against a dense one on those values (R55);
//  3. every arm is NAMED on the candidate and travels onto the rendered hit, and
//     an empty arm happens only when recall published no evidence at all (R57).
//
// No embedder, no View and no Store: these are pure values, which is the layer
// the ruling changed.

import (
	"math"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// whiffEvidenceItem builds one recall page item carrying exactly the per-arm
// evidence a case is about. Nothing else on the item matters to the arm
// derivation, which is itself part of the point: the arm comes from the
// evidence, never from the page's fused Score or rank.
func whiffEvidenceItem(id int64, evidence *seam.PalaceRecallEvidence) seam.PalaceRecallItem {
	return seam.PalaceRecallItem{
		Database: "prime",
		Memory:   seam.PalaceMemorySummary{ID: id, Subject: "subject-" + string(rune('a'+id))},
		// A fused score high enough to be tempting and meaningless if read: the
		// derivation must ignore it entirely.
		Score:    0.049,
		Rank:     1,
		Evidence: evidence,
	}
}

// TestWhiffLexicalOnlyCandidateIsAdmitted is ruling 55's headline case. The gate
// accepted this candidate by its BM25F floor and it has no cosine; before the
// ruling whiffCandidateScore returned 0 for it and every later stage suppressed
// it, so a keyword-only memory could never stir.
func TestWhiffLexicalOnlyCandidateIsAdmitted(t *testing.T) {
	item := whiffEvidenceItem(1, &seam.PalaceRecallEvidence{
		BM25FScore:         1.4,
		BM25FMatchedFields: []string{"subject", "content"},
	})

	arm, score, terms := whiffArmEvidence(item)
	if arm != WhiffArmLexical {
		t.Fatalf("arm = %q, want %q: the gate accepted this candidate on the lexical arm alone", arm, WhiffArmLexical)
	}
	if want := 1.4 / RelevanceBM25FFloor; score != want {
		t.Fatalf("score = %v, want the gate-normalised %v (bm25f over its own floor), not a cosine and not 0", score, want)
	}
	if score < WhiffAdmissionThreshold() {
		t.Fatalf("score %v is below the admission floor %v; a gate-normalised lexical score must clear it by construction",
			score, WhiffAdmissionThreshold())
	}
	if len(terms) != 2 || terms[0] != "subject" || terms[1] != "content" {
		t.Fatalf("terms = %v, want the lexical arm's own match list", terms)
	}

	// The pack is the admission gate the old fail-closed path defeated. It must
	// admit this candidate on the threshold branch, not on the anchor bypass.
	candidate := WhiffCandidate{Database: "prime", MemoryID: 1, Subject: "keyword only",
		Score: score, Arm: arm, MatchedFields: terms}
	payload := PackWhiffPayload([]WhiffCandidate{candidate})
	if len(payload.Hits) != 1 {
		t.Fatalf("hits = %#v, want the lexical-only candidate rendered", payload.Hits)
	}
	hit := payload.Hits[0]
	if hit.AdmittedBy != WhiffReasonAdmittedThreshold {
		t.Fatalf("AdmittedBy = %q, want %q: admitted on its own arm, not rescued as an anchor",
			hit.AdmittedBy, WhiffReasonAdmittedThreshold)
	}
	if hit.Arm != WhiffArmLexical || len(hit.MatchedFields) != 2 {
		t.Fatalf("rendered provenance = %q/%v, want the lexical arm and its match list (R57)", hit.Arm, hit.MatchedFields)
	}
}

// whiffArmCohort builds a two-candidate cohort from one lexical BM25F score and
// one dense cosine, in the order that would make a position-sensitive
// implementation pass by accident: the dense candidate first.
func whiffArmCohort(t *testing.T, bm25f, cosine float64) []WhiffCandidate {
	t.Helper()
	lexicalArm, lexicalScore, _ := whiffArmEvidence(whiffEvidenceItem(1,
		&seam.PalaceRecallEvidence{BM25FScore: bm25f, BM25FMatchedFields: []string{"subject"}}))
	denseArm, denseScore, _ := whiffArmEvidence(whiffEvidenceItem(2,
		&seam.PalaceRecallEvidence{DenseRawCosine: cosine, DenseCohort: "test-cohort"}))
	if lexicalArm != WhiffArmLexical || denseArm != WhiffArmDense {
		t.Fatalf("arms = %q/%q, want lexical and dense", lexicalArm, denseArm)
	}
	if lexicalScore <= denseScore {
		t.Fatalf("lexical %v is not above dense %v; the two arms' gate-normalised values are what order the cohort",
			lexicalScore, denseScore)
	}
	return []WhiffCandidate{
		{Database: "prime", MemoryID: 2, Subject: "dense", Score: denseScore, Arm: denseArm},
		{Database: "prime", MemoryID: 1, Subject: "lexical", Score: lexicalScore, Arm: lexicalArm},
	}
}

// TestWhiffLexicalOnlyCandidateOrdersOnItsGateNormalisedScore is the second half
// of ruling 55: "Ordering uses the arm's own gate-normalised score." Each arm's
// own normalised value is what the margin gate weighs, and no second number is
// introduced to make the two arms comparable.
//
// ★ AMENDED BY R63 (prime, 2026-09-22). This test previously asserted that the
// lexical candidate was admitted as "the cohort's top normalised score" and the
// dense candidate suppressed as its runner-up. That was the cross-arm comparison
// the prime then ruled out: "the margin comparison ... compares candidates within
// the same arm only; no cross-arm margin exists in v1." Each candidate is now the
// only candidate on its own arm, so each clears its own arm's gate, and neither is
// the other's runner-up. The ruled behavior is asserted; the pre-ruling assertion
// is recorded here rather than deleted silently.
func TestWhiffLexicalOnlyCandidateOrdersOnItsGateNormalisedScore(t *testing.T) {
	// A lexical arm at 2.0 against a dense arm at 0.82. Both clear the admission
	// bar on their own arm, and each is alone on that arm.
	cohort := whiffArmCohort(t, 2.0, 0.82)
	margin := NewWhiffMarginStage(cohort)
	for i, want := range []WhiffArm{WhiffArmDense, WhiffArmLexical} {
		if cohort[i].Arm != want {
			t.Fatalf("cohort[%d] arm = %q, want %q", i, cohort[i].Arm, want)
		}
		decision := margin.Evaluate(&cohort[i])
		if !decision.Admit {
			t.Fatalf("margin ruling on the %s leader = %+v, want admitted: it is its own arm's only candidate (R63)",
				want, decision)
		}
		if decision.Reason != WhiffReasonAdmittedThreshold {
			t.Fatalf("%s leader admitted as %q, want %q", want, decision.Reason, WhiffReasonAdmittedThreshold)
		}
	}
}

// TestWhiffMixedArmCohortIsNotACrossArmMargin is ruling 63's own case, replacing
// the pre-ruling TestWhiffMixedArmCohortCanBeAmbiguous.
//
// A dense score is bounded by 1.0 and a gate-normalised lexical score is not
// bounded above, so subtracting one from the other subtracts two different units.
// The old test pinned the consequence — a lexical 1.4 and a dense 0.82 landing
// 0.58 apart suppressed BOTH as ambiguous — and reported it as a flagged
// consequence rather than deciding it. The prime decided it: the two are on
// different arms, so there is no margin between them at all, and each is judged
// against its own arm's runner-up or, with none, against the admission bar alone.
func TestWhiffMixedArmCohortIsNotACrossArmMargin(t *testing.T) {
	cohort := whiffArmCohort(t, 1.4, 0.82) // 0.58 apart, which used to suppress both
	margin := NewWhiffMarginStage(cohort)
	for i := range cohort {
		decision := margin.Evaluate(&cohort[i])
		if !decision.Admit {
			t.Fatalf("candidate %d (%s) = %+v, want admitted: 1.4 and 0.82 are on different arms and are never subtracted (R63)",
				cohort[i].MemoryID, cohort[i].Arm, decision)
		}
	}

	// The same 0.58 separation still suppresses BOTH when it is WITHIN one arm.
	// That is the half of the old assertion the ruling keeps, and it is what makes
	// this a scoping change rather than a loosening of the bar.
	// Both on the lexical arm, whose gate-normalised scale is unbounded above, so
	// the pair can sit 0.58 apart with BOTH independently above the 0.60 bar: the
	// suppression can then only come from the margin and never from the floor.
	sameArm := []WhiffCandidate{
		{Database: "prime", MemoryID: 3, Subject: "lexical high", Score: 2.00, Arm: WhiffArmLexical},
		{Database: "prime", MemoryID: 4, Subject: "lexical low", Score: 1.42, Arm: WhiffArmLexical},
	}
	within := NewWhiffMarginStage(sameArm)
	for i := range sameArm {
		decision := within.Evaluate(&sameArm[i])
		if decision.Admit {
			t.Fatalf("same-arm candidate %d = %+v, want suppressed: %v and %v are one arm's two values, 0.58 apart, under the %v bar",
				sameArm[i].MemoryID, decision, sameArm[0].Score, sameArm[1].Score, WhiffAdmissionThreshold())
		}
		if decision.Reason != WhiffReasonAmbiguousMargin {
			t.Fatalf("same-arm candidate %d suppressed as %q, want %q so the silence names the real cause",
				sameArm[i].MemoryID, decision.Reason, WhiffReasonAmbiguousMargin)
		}
	}
}

// TestWhiffArmIsTheGatesAcceptingArm pins the precedence to recall's own
// (DecideRelevance: anchor, then dense, then lexical) for every combination that
// reaches this derivation, including the one the ruling exists for — dense
// evidence present but BELOW its floor while the lexical arm cleared, where the
// gate accepted on lexical and so must this.
func TestWhiffArmIsTheGatesAcceptingArm(t *testing.T) {
	for _, row := range []struct {
		name     string
		evidence *seam.PalaceRecallEvidence
		arm      WhiffArm
		score    float64
	}{
		{"dense alone", &seam.PalaceRecallEvidence{DenseRawCosine: 0.77}, WhiffArmDense, 0.77},
		{"lexical alone", &seam.PalaceRecallEvidence{BM25FScore: 2.0}, WhiffArmLexical, 2.0},
		{"dense below its floor, lexical above", &seam.PalaceRecallEvidence{DenseRawCosine: 0.41, BM25FScore: 1.25},
			WhiffArmLexical, 1.25},
		{"both arms cleared", &seam.PalaceRecallEvidence{DenseRawCosine: 0.9, BM25FScore: 3.0}, WhiffArmDense, 0.9},
		{"anchor with dense", &seam.PalaceRecallEvidence{AnchorKind: "identifier", DenseRawCosine: 0.88},
			WhiffArmAnchor, 0.88},
		{"anchor alone carries no score", &seam.PalaceRecallEvidence{AnchorKind: "identifier"}, WhiffArmAnchor, 0},
		{"no arm cleared a floor", &seam.PalaceRecallEvidence{DenseRawCosine: 0.2, BM25FScore: 0.5}, "", 0},
		{"non-finite never clears", &seam.PalaceRecallEvidence{DenseRawCosine: math.Inf(1),
			BM25FScore: math.NaN()}, "", 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			arm, score, _ := whiffArmEvidence(whiffEvidenceItem(1, row.evidence))
			if arm != row.arm {
				t.Fatalf("arm = %q, want %q", arm, row.arm)
			}
			if score != row.score {
				t.Fatalf("score = %v, want %v", score, row.score)
			}
		})
	}
}

// TestWhiffUnknownArmOnlyWhenEvidenceIsAbsent is ruling 57's honesty rule at its
// source: the rendered "[?]" tag may appear only for a hit whose arm was never
// observed. Absent evidence is that state; present evidence never produces it
// unless no arm cleared a floor, which recall's gate should not have published.
func TestWhiffUnknownArmOnlyWhenEvidenceIsAbsent(t *testing.T) {
	arm, score, terms := whiffArmEvidence(whiffEvidenceItem(1, nil))
	if arm != "" || score != 0 || terms != nil {
		t.Fatalf("absent evidence produced arm %q score %v terms %v, want an unnamed arm and no number", arm, score, terms)
	}

	// The anchor bool stays exactly the anchor arm, so the rescue path and the
	// named arm cannot disagree about one candidate.
	anchorArm, _, _ := whiffArmEvidence(whiffEvidenceItem(1, &seam.PalaceRecallEvidence{AnchorKind: "path"}))
	candidate := WhiffCandidate{Database: "prime", MemoryID: 1, Subject: "anchored",
		Arm: anchorArm, ExactAnchor: anchorArm == WhiffArmAnchor}
	if !candidate.ExactAnchor {
		t.Fatal("an anchor-armed candidate is not marked ExactAnchor; the rescue path would never see it")
	}
	payload := PackWhiffPayload([]WhiffCandidate{candidate})
	if len(payload.Hits) != 1 || payload.Hits[0].Arm != WhiffArmAnchor {
		t.Fatalf("hits = %#v, want one hit naming the anchor arm", payload.Hits)
	}
	if payload.Hits[0].AdmittedBy != WhiffReasonAdmittedExactAnchor {
		t.Fatalf("AdmittedBy = %q, want the anchor rescue: an anchor is admitted without a score",
			payload.Hits[0].AdmittedBy)
	}
}

// TestWhiffMatchedFieldsAreCopied keeps the rendered hit from aliasing a slice the
// recall page still owns: the page is bounded, forwarded and reused, and a hit
// that shared its backing array would change under the reader.
func TestWhiffMatchedFieldsAreCopied(t *testing.T) {
	fields := []string{"subject", "tags"}
	_, _, terms := whiffArmEvidence(whiffEvidenceItem(1,
		&seam.PalaceRecallEvidence{BM25FScore: 1.1, BM25FMatchedFields: fields}))
	fields[0] = "tampered"
	if terms[0] != "subject" {
		t.Fatalf("terms = %v after the page's own slice was mutated, want the copy taken at derivation", terms)
	}
}
