package palace

// whiff_matched_terms_test.go — the whiff unit's matched_terms fields name the
// terms behind each admission decision, and stay bounded: a capped number of
// decisions packed whole into a capped number of fields, a capped number of
// terms per decision, each term redacted and cut.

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
// returns its event's matched_terms entries and omitted count.
func matchedTermsRun(t *testing.T, decisions int, terms []string) (entries []string, fields []string, omitted int) {
	t.Helper()
	f := newWhiffFixture(t, []whiffFixtureMemory{{"orchard irrigation", "drip valves and the pump schedule"}}, 5)
	f.logs.reset()
	ctx, unit := diag.StartUnit(context.Background(), f.log, diag.UnitSpec{Kind: whiffUnitKind, Module: seam.ModulePalaceToolFace})
	run := &whiffRun{ctx: ctx}
	for i := 0; i < decisions; i++ {
		item := seam.PalaceRecallItem{Database: "main", Memory: seam.PalaceMemorySummary{ID: int64(i + 1)}}
		recordWhiffMatchedTerms(run, item, WhiffArmLexical, whiffRuleMultiTerm, true, terms)
	}
	recordWhiffMatchedTerms(run, seam.PalaceRecallItem{Database: "main"}, WhiffArmLexical, whiffRuleStopwordsOnly, false, nil)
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
	omitted, _ = strconv.Atoi(events[0].attrs["counts.matched_terms_omitted"])
	return entries, fields, omitted
}

func TestWhiffMatchedTermsFieldIsBounded(t *testing.T) {
	// Short entries: the decision cap is what binds.
	entries, _, omitted := matchedTermsRun(t, whiffMatchedTermsEntries+5, []string{"orchard", "valves"})
	if len(entries) != whiffMatchedTermsEntries || omitted != 5 {
		t.Fatalf("short entries = %d, omitted %d; want %d and 5", len(entries), omitted, whiffMatchedTermsEntries)
	}
	if entries[0] != "main:1 lexical multi_term admitted=orchard+valves" {
		t.Fatalf("first entry = %q", entries[0])
	}

	// Long entries: the field budget binds, and every entry is whole.
	secret := "sk-ant-api03-" + strings.Repeat("Q", 60)
	terms := []string{secret, strings.Repeat("m", 50)}
	for i := 0; i < 6; i++ {
		terms = append(terms, fmt.Sprintf("term%d", i))
	}
	terms = append(terms, "ninth", "tenth")
	entries, fields, omitted := matchedTermsRun(t, whiffMatchedTermsEntries, terms)
	if len(fields) != whiffMatchedTermsFields || len(entries)+omitted != whiffMatchedTermsEntries || omitted == 0 {
		t.Fatalf("long: fields=%d entries=%d omitted=%d", len(fields), len(entries), omitted)
	}
	for i, entry := range entries {
		if !strings.HasPrefix(entry, fmt.Sprintf("main:%d lexical multi_term admitted=", i+1)) || !strings.HasSuffix(entry, "term5") {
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
	all := strings.Join(fields, "; ")
	if strings.Contains(all, "ninth") || strings.Contains(all, "sk-ant") || strings.Contains(all, "QQQQ") {
		t.Fatalf("matched_terms let through a dropped term or a credential: %q", all)
	}
}
