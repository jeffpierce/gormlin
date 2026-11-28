package palace

// whiff_matched_terms_test.go — the whiff unit's matched_terms fields name the
// terms behind each admission decision and stay bounded: a capped number of
// decisions packed whole into a capped number of fields, every decision that
// does not fit counted, a capped number of terms per decision, each cut.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// matchedTermsRun records decisions decisions with terms on one whiff unit and
// returns its event's matched_terms entries, fields and counts.
func matchedTermsRun(t *testing.T, decisions int, terms []string) (entries, fields []string, counts map[string]int) {
	t.Helper()
	f := newWhiffFixture(t, []whiffFixtureMemory{{"orchard irrigation", "drip valves and the pump schedule"}}, 5)
	f.logs.reset()
	ctx, unit := diag.StartUnit(context.Background(), f.log, diag.UnitSpec{Kind: whiffUnitKind, Module: seam.ModulePalaceToolFace})
	run := &whiffRun{ctx: ctx}
	for i := 0; i < decisions; i++ {
		item := seam.PalaceRecallItem{Database: "main", Memory: seam.PalaceMemorySummary{ID: int64(i + 1)}}
		recordWhiffMatchedTerms(run, whiffAdmissionSource{segment: i % 3}, item, WhiffArmLexical, whiffRuleMultiTerm, true, terms)
	}
	recordWhiffMatchedTerms(run, whiffAdmissionSource{}, seam.PalaceRecallItem{Database: "main"}, WhiffArmLexical,
		whiffRuleStopwordsOnly, false, nil)
	unit.End(nil)
	events := unitEvents(f, whiffUnitKind)
	if len(events) != 1 {
		t.Fatalf("whiff unit events = %d, want 1", len(events))
	}
	for i := 1; i <= whiffMatchedTermsFields+1; i++ {
		key := "matched_terms"
		if i > 1 {
			key = fmt.Sprintf("matched_terms_%d", i)
		}
		field, ok := events[0].attrs[key]
		if !ok {
			break
		}
		if i > whiffMatchedTermsFields || len(field) > whiffMatchedTermsFieldBytes {
			t.Fatalf("%s is past the field bound (%d bytes): %s", key, len(field), events[0])
		}
		fields = append(fields, field)
		entries = append(entries, strings.Split(field, "; ")...)
	}
	counts = map[string]int{}
	for _, name := range []string{"matched_terms_recorded", "matched_terms_omitted"} {
		counts[name], _ = strconv.Atoi(events[0].attrs["counts."+name])
	}
	if counts["matched_terms_recorded"] != len(entries) || counts["matched_terms_recorded"]+counts["matched_terms_omitted"] != decisions {
		t.Fatalf("recorded %d + omitted %d != %d decisions (entries %d)", counts["matched_terms_recorded"],
			counts["matched_terms_omitted"], decisions, len(entries))
	}
	return entries, fields, counts
}

func TestWhiffMatchedTermsFieldIsBounded(t *testing.T) {
	// Short entries: the decision cap is what binds.
	entries, _, counts := matchedTermsRun(t, whiffMatchedTermsEntries+5, []string{"orchard", "valves"})
	if len(entries) != whiffMatchedTermsEntries || counts["matched_terms_omitted"] != 5 {
		t.Fatalf("short entries = %d, omitted %d; want %d and 5", len(entries), counts["matched_terms_omitted"], whiffMatchedTermsEntries)
	}
	if entries[0] != "s0 main#1 lexical multi_term admitted=orchard+valves" || !strings.HasPrefix(entries[1], "s1 main#2 ") {
		t.Fatalf("entries = %q, %q", entries[0], entries[1])
	}

	// Long entries: the field budget binds, and every entry is whole.
	terms := []string{strings.Repeat("m", 50)}
	for i := 0; i < 7; i++ {
		terms = append(terms, fmt.Sprintf("term%d", i))
	}
	terms = append(terms, "ninth", "tenth")
	entries, fields, counts := matchedTermsRun(t, whiffMatchedTermsEntries, terms)
	if len(fields) != whiffMatchedTermsFields || counts["matched_terms_omitted"] == 0 {
		t.Fatalf("long: fields=%d entries=%d omitted=%d", len(fields), len(entries), counts["matched_terms_omitted"])
	}
	for i, entry := range entries {
		if !strings.HasPrefix(entry, fmt.Sprintf("s%d main#%d lexical multi_term admitted=", i%3, i+1)) || !strings.HasSuffix(entry, "term6") {
			t.Fatalf("entry %d is not whole: %q", i, entry)
		}
		shown := strings.Split(strings.SplitN(entry, "=", 2)[1], "+")
		if len(shown) != whiffMatchedTermsPerEntry {
			t.Fatalf("terms in entry = %d (%v), want %d", len(shown), shown, whiffMatchedTermsPerEntry)
		}
		for _, term := range shown {
			if len([]rune(term)) > whiffMatchedTermRunes {
				t.Fatalf("term %q is longer than %d runes", term, whiffMatchedTermRunes)
			}
		}
	}
	if strings.Contains(strings.Join(fields, "; "), "ninth") {
		t.Fatal("a term past the per-decision cap was written")
	}

	// Multibyte entries larger than a whole field: none is cut, each is
	// counted as omitted.
	wide := make([]string, whiffMatchedTermsPerEntry)
	for i := range wide {
		wide[i] = strings.Repeat(string(rune('あ'+i)), whiffMatchedTermRunes) // 96 bytes each
	}
	entries, fields, counts = matchedTermsRun(t, 3, wide)
	if len(fields) != 0 || len(entries) != 0 || counts["matched_terms_omitted"] != 3 {
		t.Fatalf("oversized multibyte: fields=%d entries=%d omitted=%d, want none written and 3 omitted",
			len(fields), len(entries), counts["matched_terms_omitted"])
	}
}
