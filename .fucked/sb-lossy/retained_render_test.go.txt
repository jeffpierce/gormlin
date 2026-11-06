package contextplan

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSealWritesShortSpansInlineFromTheRetainedText(t *testing.T) {
	long := strings.Repeat("9", inlineSpanLimit+1)
	retained := []RetainedSourceExcerpt{{ID: 1, Source: "s#a", Text: "7349215"}, {ID: 2, Source: "s#a", Text: "3"},
		{ID: 3, Source: "s#b", Text: long}, {ID: 4, Source: "s#b", Text: "two\nlines"}}
	narrative := "run ⟦R1⟧ exited ⟦R2: 4⟧; output ⟦R3: guessed⟧ and ⟦R4⟧; old ⟦R77⟧, stray ⟦Rx and ⟦R5"
	sealed, _, err := SealRetainedSummary(narrative, retained, nil)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := decodeRetainedEnvelope(sealed)
	if err != nil {
		t.Fatal(err)
	}
	want := "run ⟦R1: 7349215⟧ exited ⟦R2: 3⟧; output ⟦R3⟧ and ⟦R4⟧; old ⟦R77⟧, stray ⟦Rx and ⟦R5"
	if envelope.Narrative != want {
		t.Fatalf("narrative = %q\nwant      %q", envelope.Narrative, want)
	}
	if again := renderNarrative(envelope.Narrative, retained); again != want {
		t.Fatalf("rendering twice changed the narrative: %q", again)
	}
	if count, first, last := RetainedSummaryRefs(sealed); count != 4 || first != 1 || last != 4 {
		t.Fatalf("refs = %d %d..%d", count, first, last)
	}
}

func TestPlaceholderSafeCutNeverSplitsAPlaceholder(t *testing.T) {
	source := "before ⟦R12: abc⟧ after ⟦ stray"
	open := strings.Index(source, "⟦R12")
	for cut := open + len("⟦"); cut < strings.Index(source, " after"); cut++ { // cuts land on rune starts
		if !utf8.RuneStart(source[cut]) {
			continue
		}
		if got := PlaceholderSafeCut(source, cut); got != open && cut != strings.Index(source, "⟧")+len("⟧") {
			t.Fatalf("cut %d moved to %d, want %d", cut, got, open)
		}
	}
	if end := strings.Index(source, " after"); PlaceholderSafeCut(source, end) != end {
		t.Fatal("a cut after the placeholder moved")
	}
	if stray := len(source) - 2; PlaceholderSafeCut(source, stray) != stray {
		t.Fatal("a stray open bracket moved the cut")
	}
}

func TestToolResultDataCopyIsRetainedOnce(t *testing.T) {
	// A seam.ContentBlock marshals text before data, as a stored tool result does.
	result := `{"exit_code":3,"stdout":"run id 7349215\n"}`
	text, _ := json.Marshal(result)
	same := `{"type":"tool_result","tool_result":{"content":{"blocks":[{"type":"text","text":` + string(text) + `,"data":` + result + `}]}}}`
	r := &spanRetainer{}
	view, ok := r.json(same, "s", "")
	if !ok || !strings.Contains(view, `"data":"same JSON as text"`) || len(r.out) != 2 {
		t.Fatalf("duplicate data was retained again: %d excerpts, view %s", len(r.out), view)
	}
	other := `{"blocks":[{"text":` + string(text) + `,"data":{"exit_code":4}}]}`
	r = &spanRetainer{}
	if view, ok = r.json(other, "s", ""); !ok || len(r.out) != 3 || r.out[2].Text != "4" {
		t.Fatalf("different data was not walked: %#v %s", r.out, view)
	}
}
