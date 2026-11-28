package palace

// whiff_quoted_credential_test.go — ways a matched_terms entry went wrong on
// 34c71e3: an anchor segment that holds only a quoted credential value, its
// label left in the prompt, logged the value's terms; a database named like a
// credential key had its memory id erased by diag's redaction while the
// decision still counted as recorded; and a credential cut by recall's
// query-size bound left stub tokens no pattern recognises. Every credential is
// synthetic.

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWhiffQuotedCredentialAnchorsNeverReachTheLogger(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"ochre gerbil rotation", "the ochre gerbil vault for the orchard irrigation pump and the tapir lemur runbook"},
		{"tapir lemur quince", "quince lemur tapir notes: ochre gerbil pump schedule for the orchard irrigation"},
	}, 20)
	f.logs.reset()
	prompt := `why does the orchard irrigation pump schedule fail after I set password="Ochre-Gerbil-ζeta9" ` +
		`and {"api_key":"Ünïcode-Tapir-77"} and SECRET=` + "`Quince-Lemur-ξ4`" + ` on the pump?`
	observation := f.pipeline(f.store, f.recall).Run(context.Background(), prompt, "")

	anchors := 0
	for _, recall := range unitEvents(f, recallUnitKind) {
		if recall.attrs["segment_kind"] == string(WhiffSegmentAnchor) {
			anchors++
		}
	}
	if anchors == 0 {
		t.Fatalf("no anchor segment was recalled, so the quoted values were not lifted out (considered=%d)", observation.Considered)
	}
	whiff := whiffDoneLine(t, f)
	if !strings.Contains(whiff.attrs["matched_terms"], whiffRedactedTerm) {
		t.Fatalf("no protected matched term on the whiff: %s", whiff)
	}
	for _, record := range f.logs.matching(nil, "") {
		rendered := strings.ToLower(record.String())
		for _, fragment := range []string{"ochre", "gerbil", "ζeta9", "ünïcode", "tapir", "quince", "lemur", "ξ4"} {
			if strings.Contains(rendered, fragment) {
				t.Fatalf("credential fragment %q reached the logger: %s", fragment, record)
			}
		}
	}
	t.Logf("anchor recalls=%d matched_terms: %s", anchors, whiff.attrs["matched_terms"])
}

func TestWhiffMatchedTermsKeepIdentityForCredentialNamedDatabases(t *testing.T) {
	f := newWhiffFixture(t, nil, 0)
	f.logs.reset()
	ctx, unit := diag.StartUnit(context.Background(), f.log, diag.UnitSpec{Kind: whiffUnitKind, Module: seam.ModulePalaceToolFace})
	run := &whiffRun{ctx: ctx}
	for i, database := range []string{"api_key", "github_token", "db_password"} {
		item := seam.PalaceRecallItem{Database: database, Memory: seam.PalaceMemorySummary{ID: int64(41 + i)}}
		recordWhiffMatchedTerms(run, whiffAdmissionSource{segment: i}, item, WhiffArmLexical, whiffRuleMultiTerm, true,
			[]string{"orchard", "valves"})
	}
	unit.End(nil)
	events := unitEvents(f, whiffUnitKind)
	if len(events) != 1 {
		t.Fatalf("whiff unit events = %d, want 1", len(events))
	}
	field := events[0].attrs["matched_terms"]
	want := "s0 api_key#41 lexical multi_term admitted=orchard+valves; s1 github_token#42 lexical multi_term admitted=orchard+valves; " +
		"s2 db_password#43 lexical multi_term admitted=orchard+valves"
	if field != want || events[0].attrs["counts.matched_terms_recorded"] != "3" {
		t.Fatalf("emitted matched_terms = %q (recorded %s), want %q", field, events[0].attrs["counts.matched_terms_recorded"], want)
	}
	t.Logf("emitted matched_terms: %s", field)
}

// An entry the redaction would still change is omitted and counted, never
// recorded altered.
func TestWhiffMatchedTermsOmitAnEntryRedactionWouldChange(t *testing.T) {
	var m whiffMatchedTerms
	if m.add("s0 main#1 lexical multi_term admitted=password=hunter2") || len(m.fields) != 0 {
		t.Fatalf("an entry diag would redact was recorded: %v", m.fields)
	}
	if !m.add("s0 main#1 lexical multi_term admitted=orchard+valves") {
		t.Fatal("a clean entry was refused")
	}
}

// A credential that whiffRecallQuery's 4096-byte cut runs through still marks
// every token the cut query yields from it, at every cut position. A JSON
// key's name is a label that diag keeps too, so it is not asked for.
func TestWhiffSensitiveTermsSurviveTheQueryCut(t *testing.T) {
	for _, secret := range []string{syntheticAnthropicKey, syntheticPassword, syntheticBearer, `{"api_key":"Ünïcode-Tapir-77"}`} {
		for back := 1; back < len(secret); back++ {
			text := strings.Repeat("orchard ", 600)[:seam.PalaceRecallMaxQueryBytes-back-1] + " " + secret + " pump"
			query := whiffRecallQuery(text)
			if len(query) >= len(text) {
				t.Fatalf("query was not cut (%d of %d bytes)", len(query), len(text))
			}
			sensitive := whiffSegmentSensitive(nil, text, query)
			tail := query[strings.LastIndex(query, " ")+1:]
			for _, token := range TokenizeFieldStats(tail) {
				if strings.Contains(`"api_key":`, token) && strings.HasPrefix(secret, "{") {
					continue
				}
				if _, ok := sensitive[token]; !ok {
					t.Errorf("cut %d bytes into %.12q: token %q is not protected", back, secret, token)
				}
			}
		}
	}
}
