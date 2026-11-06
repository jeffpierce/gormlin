package contextplan

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestSummarySourceViewsKeepIntentProseAndExactSpans(t *testing.T) {
	objective := "Please reconcile all 8 constraints and the 180 associated rows before calling this complete."
	currentRecord := "CASE_A=alpha — exact current association\r\nCASE_B=βeta — exact current association\n"
	canonical := sourceFixture(t, "Earlier request still has an unresolved objective.", []any{
		map[string]any{"kind": "committed_entry", "generation": 21, "operation_id": "current-op",
			"user_data": []any{
				map[string]any{"type": "text", "text": objective},
				map[string]any{"type": "text", "text": currentRecord},
			}},
	})
	type userView struct {
		Rows []struct {
			User []struct {
				Text string `json:"text"`
			} `json:"user_data"`
		} `json:"removed_source_data"`
	}

	spans, retained, _, err := prepareSummarySource(canonical, false, SourceViewSpans)
	if err != nil {
		t.Fatal(err)
	}
	var view userView
	if err := json.Unmarshal([]byte(spans), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Rows) != 1 || len(view.Rows[0].User) != 2 ||
		view.Rows[0].User[0].Text != "Please reconcile all ⟦R1: 8⟧ constraints and the ⟦R2: 180⟧ associated rows before calling this complete." {
		t.Fatalf("spans view lost the objective's prose: %s", spans)
	}
	want := []string{"8", "180", "CASE_A=alpha", "CASE_B=βeta"}
	if len(retained) != len(want) {
		t.Fatalf("retained %#v", retained)
	}
	for i := range want {
		if retained[i].Text != want[i] || retained[i].ID != i+1 {
			t.Fatalf("exact retained span %d = %#v, want %q", i, retained[i], want[i])
		}
	}
	legacy, legacyCopies, _, err := prepareRetainedSource(canonical, false)
	if err != nil || spans != legacy || !reflect.DeepEqual(retained, legacyCopies) {
		t.Fatal("spans view diverged from the extractor")
	}

	historical, historicalCopies, _, err := prepareSummarySource(canonical, false, SourceViewHistorical)
	if err != nil {
		t.Fatal(err)
	}
	if historical != canonical || !reflect.DeepEqual(historicalCopies, retained) {
		t.Fatal("historical view hid or changed original user intent/source text")
	}
	passedThrough, canonicalCopies, _, err := prepareSummarySource(canonical, false, SourceViewCanonical)
	if err != nil || passedThrough != canonical || !reflect.DeepEqual(canonicalCopies, retained) {
		t.Fatal("canonical compatibility view changed source bytes or retained copies")
	}
	if _, _, _, err := prepareSummarySource(canonical, false, "opaque-literals-v1"); err == nil {
		t.Fatal("the retired opaque view still prepared a source")
	}
}

func TestHistoricalSummarySourceUnwrapsOnlyHostSealedPrior(t *testing.T) {
	old := RetainedSourceExcerpt{ID: 1, Source: "sha256:old-digest#removed_source_data[0].user_data[0].text", Part: "bytes:0-38", Text: "OLD_REQUEST=keep its exact association"}
	sealed, _, err := SealRetainedSummary("Prior narrative still has unresolved work.", []RetainedSourceExcerpt{old}, nil)
	if err != nil {
		t.Fatal(err)
	}
	current := "CURRENT=independent row"
	canonical := sourceFixture(t, sealed, []any{
		map[string]any{"kind": "committed_entry", "generation": 22, "operation_id": "new-op",
			"user_data": []any{map[string]any{"type": "text", "text": current}}},
	})

	historical, copies, _, err := prepareSummarySource(canonical, true, SourceViewHistorical)
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Prior     string                  `json:"prior_summary"`
		PriorData []RetainedSourceExcerpt `json:"prior_retained_source_data"`
		Rows      []json.RawMessage       `json:"removed_source_data"`
	}
	if err := json.Unmarshal([]byte(historical), &view); err != nil {
		t.Fatal(err)
	}
	if view.Prior != "Prior narrative still has unresolved work." || strings.Contains(view.Prior, retainedEnvelopeFormat) {
		t.Fatal("historical view exposed the seal instead of its narrative")
	}
	if !reflect.DeepEqual(view.PriorData, []RetainedSourceExcerpt{old}) {
		t.Fatalf("prior exact excerpts were not separated intact: %#v", view.PriorData)
	}
	var currentRow struct {
		User []struct {
			Text string `json:"text"`
		} `json:"user_data"`
	}
	if len(view.Rows) != 1 || json.Unmarshal(view.Rows[0], &currentRow) != nil || len(currentRow.User) != 1 || currentRow.User[0].Text != current {
		t.Fatal("current source row was changed or duplicated into prior data")
	}
	if len(copies) != 2 || copies[0] != old || copies[1].ID != 2 || copies[1].Text != "CURRENT=independent" {
		t.Fatalf("returned exact copies did not preserve prior/current provenance: %#v", copies)
	}
}
