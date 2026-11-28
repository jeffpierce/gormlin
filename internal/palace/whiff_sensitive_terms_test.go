package palace

// whiff_sensitive_terms_test.go — terms recall derives from a credential-shaped
// span of the prompt are found on the original text, before tokenizing splits
// the credential into words no pattern recognises, and never reach a log line.
// Every credential here is synthetic.

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	syntheticAnthropicKey = "sk-ant-api03-Vx7Kq9Lm2Np4Rs6Tu8Wy0Za1Bc3De5Fg7Hj9KlQuokka"
	syntheticPassword     = "password=Grüße-Geheimnis-ß42Wombat"
	syntheticBearer       = "Authorization: Bearer zeppelin.marmot-Δelta9"
)

func TestWhiffSensitiveTermsComeFromSpansBeforeSplitting(t *testing.T) {
	query := "rotate the orchard deploy key " + syntheticAnthropicKey + " then " + syntheticPassword +
		" and " + syntheticBearer + ` with {"api_key":"Ünïcode-Tapir-77"} for the pump schedule`
	sensitive := whiffSensitiveTerms(query)
	for _, fragment := range []string{"sk", "ant", "api03", "vx7kq9lm2np4rs6tu8wy0za1bc3de5fg7hj9klquokka",
		"grüße", "geheimnis", "ß42wombat", "password", "zeppelin", "marmot", "δelta9", "ünïcode", "tapir", "77"} {
		if _, ok := sensitive[fragment]; !ok {
			t.Errorf("fragment %q of a credential is not protected", fragment)
		}
	}
	for _, ordinary := range []string{"rotate", "orchard", "deploy", "pump", "schedule"} {
		if _, ok := sensitive[ordinary]; ok {
			t.Errorf("ordinary word %q was protected", ordinary)
		}
	}
	if whiffSensitiveTerms("why did we raise the compositor frame budget") != nil {
		t.Error("a query with no credential produced protected terms")
	}
	shown, protected := protectWhiffTerms([]string{"orchard", "geheimnis", "tapir", "pump"}, whiffAdmissionSource{sensitive: sensitive})
	if protected != 2 || strings.Join(shown, "+") != "orchard+<redacted>+<redacted>+pump" {
		t.Fatalf("protect = %v (%d)", shown, protected)
	}
}

// TestWhiffCredentialFragmentsNeverReachTheLogger runs a real whiff over a
// prompt holding synthetic credentials whose fragments the stored memories
// share, so the lexical arm matches them, and reads every record the logger
// was handed.
func TestWhiffCredentialFragmentsNeverReachTheLogger(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"orchard geheimnis rotation", "the orchard geheimnis vault and the zeppelin marmot runbook for the irrigation pump"},
		{"irrigation pump geheimnis", "geheimnis tapir notes: zeppelin marmot pump schedule for the orchard irrigation"},
	}, 20)
	ctx, caller := diag.StartUnit(context.Background(), f.log, diag.UnitSpec{Kind: "test.caller",
		Module: seam.ModulePalaceToolFace, OperationID: "op-secret-turn"})
	f.logs.reset()
	prompt := "why does the orchard irrigation pump schedule keep failing after I set " + syntheticPassword +
		" and " + syntheticBearer + "? Also the orchard geheimnis rotation with " + syntheticAnthropicKey + " please."
	observation := f.pipeline(f.store, f.recall).Run(ctx, prompt, "")
	caller.End(nil)

	whiff := whiffDoneLine(t, f)
	if whiff.attrs["matched_terms"] == "" || whiff.attrs["counts.matched_terms_protected"] == "" ||
		!strings.Contains(whiff.attrs["matched_terms"], whiffRedactedTerm) {
		t.Fatalf("no protected matched term on the whiff (considered=%d): %s", observation.Considered, whiff)
	}
	for _, record := range f.logs.matching(nil, "") {
		rendered := strings.ToLower(record.String())
		for _, fragment := range []string{"geheimnis", "grüße", "ß42wombat", "zeppelin", "marmot", "δelta9",
			"api03", "vx7kq9", "quokka", "wombat"} {
			if strings.Contains(rendered, fragment) {
				t.Fatalf("credential fragment %q reached the logger: %s", fragment, record)
			}
		}
	}

	// Each recall unit names its segment, and every matched_terms entry's
	// segment is one a recall unit served.
	served := map[string]bool{}
	for _, recall := range unitEvents(f, recallUnitKind) {
		if recall.attrs["segment"] == "" || recall.attrs["segment_kind"] == "" || recall.attrs["parent_unit_id"] != whiff.attrs["unit_id"] {
			t.Fatalf("recall unit without its segment: %s", recall)
		}
		served["s"+recall.attrs["segment"]] = true
	}
	for _, entry := range strings.Split(whiff.attrs["matched_terms"], "; ") {
		if segment := strings.Fields(entry)[0]; !served[segment] {
			t.Fatalf("entry %q names segment %s, which no recall unit served (%v)", entry, segment, served)
		}
	}
	t.Logf("whiff matched_terms: %s", whiff.attrs["matched_terms"])
}
