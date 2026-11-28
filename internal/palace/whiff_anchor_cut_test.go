package palace

// whiff_anchor_cut_test.go — on c3ff82f an anchor that a pattern's length
// bound cut out of the middle of a credential (the error line's 200
// characters, whiff_segmentation_anchors.go) left stub tokens neither its own
// text nor the prompt's exact tokens marked, and matched_terms logged them.
// Every credential is synthetic.

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// errorLineCutAt is a prompt whose error line runs 200 runes past its colon
// and ends `cut` bytes into secret, so the error-line anchor holds only the
// head of secret. lead is the text between the colon and the padding.
func errorLineCutAt(lead, secret string, cut int) (prompt string, secretAt int) {
	pad := 200 - utf8.RuneCountInString(lead) - 2 - utf8.RuneCountInString(secret[:cut])
	head := "error:" + lead + " " + strings.Repeat("z", pad) + " "
	return "why is the pump down?\n" + head + secret + " again\n", len("why is the pump down?\n") + len(head)
}

func TestWhiffErrorLineAnchorCutNeverLogsAStub(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"orchard pump key rotation", "orchard irrigation pump rejected the sk-ant-api03-vx7kq9 key during rotation"},
	}, 20)
	f.logs.reset()
	prompt, _ := errorLineCutAt(" orchard irrigation pump rejected", syntheticAnthropicKey, len("sk-ant-api03-Vx7Kq9"))
	f.pipeline(f.store, f.recall).Run(context.Background(), prompt, "")
	anchored := false
	for _, recall := range unitEvents(f, recallUnitKind) {
		anchored = anchored || recall.attrs["segment_kind"] == string(WhiffSegmentAnchor)
	}
	if !anchored {
		t.Fatal("no anchor segment was recalled")
	}
	whiff := whiffDoneLine(t, f)
	if !strings.Contains(whiff.attrs["matched_terms"], whiffRedactedTerm) {
		t.Fatalf("no protected matched term on the whiff: %s", whiff)
	}
	for _, record := range f.logs.matching(nil, "") {
		if strings.Contains(strings.ToLower(record.String()), "vx7kq9") {
			t.Fatalf("the cut key's stub reached the logger: %s", record)
		}
	}
	t.Logf("matched_terms: %s", whiff.attrs["matched_terms"])
}

// Every anchor's tokens drawn from a credential's bytes are protected, for
// every place the error line's bound can fall inside it.
func TestWhiffAnchorSourcesProtectEveryCutOfACredential(t *testing.T) {
	cuts := 0
	for _, secret := range []string{syntheticAnthropicKey, syntheticPassword, syntheticBearer, `{"api_key":"Ünïcode-Tapir-77"}`} {
		for cut := 1; cut < len(secret); cut++ {
			if !utf8.RuneStart(secret[cut]) {
				continue
			}
			prompt, at := errorLineCutAt(" pump rejected", secret, cut)
			run := &whiffRun{ctx: context.Background()}
			run.notePromptSensitivity(prompt)
			for _, segment := range NewWhiffSegmenter(nil).Segment(context.Background(), prompt).Segments {
				lo, ok := run.placed(segment)
				if !ok {
					t.Fatalf("anchor %q has no place in the prompt", segment.Text)
				}
				hi := lo + len(segment.Text)
				if hi <= at || lo >= at+len(secret) {
					continue
				}
				if hi < at+len(secret) {
					cuts++
				}
				source := run.admissionSource(segment, whiffRecallQuery(segment.Text))
				part := prompt[max(lo, at):min(hi, at+len(secret))]
				for _, token := range TokenizeFieldStats(part) {
					if strings.HasPrefix(secret, "{") && strings.Contains(`"api_key":`, token) {
						continue
					}
					if !source.protects(token) {
						t.Errorf("anchor %q cut %d bytes into %.12q: token %q is not protected", segment.Text, cut, secret, token)
					}
				}
			}
		}
	}
	if cuts == 0 {
		t.Fatal("no anchor ended inside a credential")
	}
}

// A caller that could not settle the prompt's sensitivity gets no term
// text, and the spans it hands over are protected though the prompt Palace
// sees no longer shows their shape.
func TestWhiffCallerSensitivityIsHonoured(t *testing.T) {
	ctx := seam.WithPalacePromptSensitivity(context.Background(), seam.PalacePromptSensitivity{Spans: []string{"Quince-Lemur"}})
	run := &whiffRun{ctx: ctx}
	run.notePromptSensitivity("pump quince lemur orchard")
	source := run.admissionSource(WhiffSegment{Text: "pump quince lemur orchard"}, "pump quince lemur orchard")
	if !source.protects("quince") || !source.protects("quince-lemur") || source.protects("orchard") {
		t.Fatalf("handed-over span not protected exactly: %v", source.sensitive)
	}
	ctx = seam.WithPalacePromptSensitivity(context.Background(), seam.PalacePromptSensitivity{Uncertain: true})
	run = &whiffRun{ctx: ctx}
	run.notePromptSensitivity("pump orchard")
	if shown, n := protectWhiffTerms([]string{"pump", "orchard"}, run.admissionSource(WhiffSegment{Text: "pump orchard"}, "pump orchard")); n != 2 {
		t.Fatalf("uncertain prompt showed terms: %v", shown)
	}
}

// Through the pipeline: terms of a span the caller handed over stay out of
// every record though the prompt Palace sees shows no credential shape.
func TestWhiffCallerSpansNeverReachTheLogger(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"quince lemur pump", "the orchard irrigation pump quince lemur schedule"},
	}, 20)
	f.logs.reset()
	ctx := seam.WithPalacePromptSensitivity(context.Background(),
		seam.PalacePromptSensitivity{Spans: []string{"SECRET=Quince-Lemur"}})
	f.pipeline(f.store, f.recall).Run(ctx, "why does the orchard irrigation pump quince lemur schedule fail?", "")
	whiff := whiffDoneLine(t, f)
	if !strings.Contains(whiff.attrs["matched_terms"], whiffRedactedTerm) {
		t.Fatalf("no protected matched term on the whiff: %s", whiff)
	}
	for _, record := range f.logs.matching(nil, "") {
		if rendered := strings.ToLower(record.String()); strings.Contains(rendered, "quince") || strings.Contains(rendered, "lemur") {
			t.Fatalf("a handed-over span's term reached the logger: %s", record)
		}
	}
	t.Logf("matched_terms: %s", whiff.attrs["matched_terms"])
}
