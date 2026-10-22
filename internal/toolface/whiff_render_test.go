package toolface

// whiff_render_test.go — W-native; no quarry provenance. The quarry test the
// port manifest names for whiff_render.go (`whiff_test.go`) is not carried: every
// case in it builds the quarry's package-local MemoryWhiff/Recaller pair and a
// *Server with a whiffSeen map on it, and neither type exists here (see
// whiff_render.go's seam-adaptation header). Not carried, covered by the cases
// below, which assert the same two rules at W's own types: a rendered line names
// the retrieval arm and never the score, and a subject is never truncated.
//
// Ruling 57 is what makes the first rule assertable at all. Until it landed the
// rendered hit carried no arm and provenanceTag returned "[?]" for every hit,
// which asserted an unknown the pipeline was holding. Each arm is proven to
// render here, and "[?]" is proven to be reachable only for a hit whose arm was
// genuinely unobserved.
//
// Ruling 63 adds a third rule to this function: the block is rendered arm-major
// (dense, lexical, anchor, unobserved) and then by descending score within one
// arm. Ruling 64 renamed the hit's match list MatchedTerms -> MatchedFields, which
// is what the `fields:` label in the lexical tag has always described.

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
)

func TestProvenanceTagRendersEachArm(t *testing.T) {
	for _, row := range []struct {
		name string
		hit  palace.WhiffRenderedHit
		want string
	}{
		{"dense", palace.WhiffRenderedHit{Arm: palace.WhiffArmDense}, "[sem]"},
		{"anchor", palace.WhiffRenderedHit{Arm: palace.WhiffArmAnchor}, "[anchor]"},
		{"lexical with its match list", palace.WhiffRenderedHit{Arm: palace.WhiffArmLexical,
			MatchedFields: []string{"subject", "content"}}, "[kw fields:subject,content]"},
		{"lexical with no match list", palace.WhiffRenderedHit{Arm: palace.WhiffArmLexical}, "[kw]"},
		// The ONLY unknown: recall published no per-arm evidence for this hit, so
		// the pipeline named no arm either.
		{"arm genuinely unobserved", palace.WhiffRenderedHit{}, "[?]"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := provenanceTag(row.hit); got != row.want {
				t.Fatalf("provenanceTag = %q, want %q", got, row.want)
			}
		})
	}
}

// TestFormatWhiffsRendersProvenanceAndNeverTheScore covers the rendered block's
// two invariants together: the arm reaches the model, and the score — which the
// quarry measured as anti-correlated with usefulness — does not, even though the
// hit carries one for receipts.
func TestFormatWhiffsRendersProvenanceAndNeverTheScore(t *testing.T) {
	hits := []palace.WhiffRenderedHit{
		{Database: "prime", MemoryID: 41, Subject: "dense hit", Arm: palace.WhiffArmDense, Score: 0.87},
		{Database: "prime", MemoryID: 42, Subject: "keyword hit", Arm: palace.WhiffArmLexical,
			MatchedFields: []string{"subject"}, Score: 1.4},
		{Database: "witness", MemoryID: 43, Subject: "anchored hit", Arm: palace.WhiffArmAnchor},
		{Database: "witness", MemoryID: 44, Subject: "unobserved arm"},
	}

	block := FormatWhiffs(hits)
	for _, want := range []string{
		"prime:41 [sem] dense hit",
		"prime:42 [kw fields:subject] keyword hit",
		"witness:43 [anchor] anchored hit",
		"witness:44 [?] unobserved arm",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("block does not contain %q:\n%s", want, block)
		}
	}
	for _, never := range []string{"0.87", "1.4"} {
		if strings.Contains(block, never) {
			t.Errorf("block renders the raw score %q, which it must never do:\n%s", never, block)
		}
	}
	// One line per hit and no second cap of its own: the pack stage already
	// bounded this slice at palace.WhiffMaxHits (ruling 56, one number, one
	// stage), and DefaultHookRecallLimit caps nothing.
	if lines := strings.Count(block, "\n- ") + 1; lines != len(hits)+1 {
		t.Fatalf("rendered %d lines for %d hits plus the header:\n%s", lines, len(hits), block)
	}
}

// TestFormatWhiffsRendersArmMajorOrder is ruling 63's rendering order at the
// surface a reader actually sees. The input is in the order a score-major sort
// would produce, which is also the order a lexical-heavy retrieval naturally
// arrives in, so the assertion cannot pass by accident.
func TestFormatWhiffsRendersArmMajorOrder(t *testing.T) {
	hits := []palace.WhiffRenderedHit{
		{Database: "prime", MemoryID: 10, Subject: "lexical strong", Arm: palace.WhiffArmLexical,
			MatchedFields: []string{"subject"}, Score: 4.0},
		{Database: "prime", MemoryID: 11, Subject: "lexical weaker", Arm: palace.WhiffArmLexical, Score: 2.0},
		{Database: "prime", MemoryID: 20, Subject: "dense strong", Arm: palace.WhiffArmDense, Score: 0.99},
		{Database: "prime", MemoryID: 21, Subject: "dense weaker", Arm: palace.WhiffArmDense, Score: 0.71},
		{Database: "witness", MemoryID: 30, Subject: "anchored", Arm: palace.WhiffArmAnchor},
		{Database: "witness", MemoryID: 40, Subject: "unobserved arm"},
	}

	block := FormatWhiffs(hits)
	want := []string{
		"prime:20 [sem] dense strong",
		"prime:21 [sem] dense weaker",
		"prime:10 [kw fields:subject] lexical strong",
		"prime:11 [kw] lexical weaker",
		"witness:30 [anchor] anchored",
		"witness:40 [?] unobserved arm",
	}
	at := -1
	for _, line := range want {
		found := strings.Index(block, line)
		if found < 0 {
			t.Fatalf("block does not contain %q:\n%s", line, block)
		}
		if found < at {
			t.Fatalf("%q renders before the line that should precede it:\n%s", line, block)
		}
		at = found
	}

	// The caller's slice is the payload the pipeline recorded; rendering it must
	// not rewrite that record.
	if hits[0].MemoryID != 10 {
		t.Fatalf("FormatWhiffs reordered its caller's payload: hits[0] = %+v", hits[0])
	}
}

// TestFormatWhiffsNeverTruncatesASubject is the quarry's task-#13 invariant,
// carried here because the rule lives on this function: cut the number of hits,
// never the length of a subject.
func TestFormatWhiffsNeverTruncatesASubject(t *testing.T) {
	subject := strings.Repeat("a verbose fact-carrying subject line ", 12)
	block := FormatWhiffs([]palace.WhiffRenderedHit{
		{Database: "prime", MemoryID: 1, Subject: subject, Arm: palace.WhiffArmDense}})
	if !strings.Contains(block, subject) {
		t.Fatalf("subject was truncated; the whole line must survive:\n%s", block)
	}
	if strings.Contains(block, "…") {
		t.Fatalf("block ellipsised a subject:\n%s", block)
	}
}

// TestFormatWhiffsEmptyRendersEmpty keeps the normal, frequent case cheap: an
// empty block is a correct result and the caller omits injection entirely.
func TestFormatWhiffsEmptyRendersEmpty(t *testing.T) {
	if got := FormatWhiffs(nil); got != "" {
		t.Fatalf("FormatWhiffs(nil) = %q, want the empty string", got)
	}
}
