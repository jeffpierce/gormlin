package contextplan

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestSummarySourceViewsKeepHistoricalIntentAndExactCopies(t *testing.T) {
	objective := "Please reconcile all 8 constraints and the 180 associated rows before calling this complete."
	currentRecord := "CASE_A=alpha — exact current association\r\nCASE_B=βeta — exact current association\n"
	canonical := sourceFixture(t, "Earlier request still has an unresolved objective.", []any{
		map[string]any{"kind": "committed_entry", "generation": 21, "operation_id": "current-op",
			"user_data": []any{
				map[string]any{"type": "text", "text": objective},
				map[string]any{"type": "text", "text": currentRecord},
			}},
	})

	historical, retained, err := prepareSummarySource(canonical, false, SourceViewHistorical)
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Rows []struct {
			User []struct {
				Text string `json:"text"`
			} `json:"user_data"`
		} `json:"removed_source_data"`
	}
	if err := json.Unmarshal([]byte(historical), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Rows) != 1 || len(view.Rows[0].User) != 2 || view.Rows[0].User[0].Text != objective || view.Rows[0].User[1].Text != currentRecord {
		t.Fatal("historical view hid or changed original user intent/source text")
	}
	if len(retained) != 2 || retained[0].Text != objective || retained[1].Text != currentRecord {
		t.Fatalf("exact retained copies differ from current user source: %#v", retained)
	}

	opaque, opaqueCopies, err := prepareSummarySource(canonical, false, SourceViewOpaque)
	if err != nil {
		t.Fatal(err)
	}
	legacy, legacyCopies, err := prepareRetainedSource(canonical, false)
	if err != nil {
		t.Fatal(err)
	}
	if opaque != legacy || !reflect.DeepEqual(opaqueCopies, legacyCopies) {
		t.Fatal("opaque compatibility view diverged from the established extractor")
	}
	passedThrough, canonicalCopies, err := prepareSummarySource(canonical, false, SourceViewCanonical)
	if err != nil {
		t.Fatal(err)
	}
	if passedThrough != canonical || !reflect.DeepEqual(canonicalCopies, legacyCopies) {
		t.Fatal("canonical compatibility view changed source bytes or retained copies")
	}
}

func TestHistoricalSummarySourceUnwrapsOnlyHostSealedPrior(t *testing.T) {
	old := RetainedSourceExcerpt{Source: "sha256:old-digest#removed_source_data[0].user_data[0].text", Text: "OLD_REQUEST=keep its exact association"}
	sealed, err := SealRetainedSummary("Prior narrative still has unresolved work.", []RetainedSourceExcerpt{old})
	if err != nil {
		t.Fatal(err)
	}
	current := "CURRENT=independent row"
	canonical := sourceFixture(t, sealed, []any{
		map[string]any{"kind": "committed_entry", "generation": 22, "operation_id": "new-op",
			"user_data": []any{map[string]any{"type": "text", "text": current}}},
	})

	historical, copies, err := prepareSummarySource(canonical, true, SourceViewHistorical)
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
	if len(copies) != 2 || copies[0] != old || copies[1].Text != current {
		t.Fatalf("returned exact copies did not preserve prior/current provenance: %#v", copies)
	}
}
