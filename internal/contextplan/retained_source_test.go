package contextplan

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRetainedSourcePreservesUserRecordsButLeavesReasoningForSummary(t *testing.T) {
	userRecords := "CASE_A=alpha — exact shared observation\r\nCASE_B=βeta — exact shared observation\n"
	reasoning := "CASE_999=internal reasoning must be summarized, not retained verbatim"
	humanMention := "I was reasoning about item 314; this is still user text."
	canonical := sourceFixture(t, "", []any{
		map[string]any{"kind": "committed_entry", "generation": 7, "operation_id": "op-7",
			"user_data":      []any{map[string]any{"type": "text", "text": userRecords}, map[string]any{"type": "text", "text": humanMention}},
			"assistant_data": []any{map[string]any{"type": "reasoning", "text": reasoning}}},
		[]any{map[string]any{"sequence": 12, "role": "user", "quoted_data": []any{map[string]any{"type": "text", "text": "ROW_A=one\r\nROW_B=two — exact suffix\r\n"}}}},
	})

	prepared, retained, err := prepareRetainedSource(canonical, false)
	if err != nil {
		t.Fatal(err)
	}
	var source struct {
		Rows []json.RawMessage `json:"removed_source_data"`
	}
	if err := json.Unmarshal([]byte(prepared), &source); err != nil {
		t.Fatal(err)
	}
	var entry struct {
		User []struct {
			Text string `json:"text"`
		} `json:"user_data"`
		Assistant []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"assistant_data"`
	}
	if err := json.Unmarshal(source.Rows[0], &entry); err != nil {
		t.Fatal(err)
	}
	if len(entry.User) != 2 || strings.Contains(entry.User[0].Text, "CASE_A") {
		t.Fatal("protected user record text remained in model summary input")
	}
	if strings.Contains(entry.User[1].Text, "314") {
		t.Fatal("literal user text mentioning reasoning was not separately protected")
	}
	if len(entry.Assistant) != 1 || entry.Assistant[0].Text != reasoning || entry.Assistant[0].Type != "reasoning" {
		t.Fatal("reasoning block was removed from summary input")
	}
	var turns []struct {
		Quoted []struct {
			Text string `json:"text"`
		} `json:"quoted_data"`
	}
	if err := json.Unmarshal(source.Rows[1], &turns); err != nil || len(turns) != 1 || len(turns[0].Quoted) != 1 || strings.Contains(turns[0].Quoted[0].Text, "ROW_A") {
		t.Fatal("sourceTurns array records were not prepared for summary")
	}
	if len(retained) != 3 {
		t.Fatalf("retained excerpt count = %d, want 3 user-text excerpts", len(retained))
	}
	joined := ""
	for _, excerpt := range retained {
		joined += excerpt.Source + "\n" + excerpt.Text + "\n"
	}
	for _, want := range []string{userRecords, humanMention, "ROW_A=one\r\nROW_B=two — exact suffix\r\n"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("exact user source text was not retained: %q", want)
		}
	}
	if strings.Contains(joined, reasoning) || strings.Contains(joined, "CASE_999") {
		t.Fatal("reasoning content appeared in the lossless appendix")
	}
	if !strings.Contains(joined, "generation=7") || !strings.Contains(joined, `operation_id="op-7"`) ||
		!strings.Contains(joined, `role="user"`) || !strings.Contains(joined, "sequence=12") ||
		!strings.Contains(joined, `type="text"`) {
		t.Fatal("excerpt coordinates omitted original entry, turn, or block metadata")
	}
}

func TestRetainedSourceHostSealCarriesAndModelJSONCannotSelfQualify(t *testing.T) {
	suffix := " — exact repeated historical observation with unicode café, stable association, and enough shared content to justify compact storage"
	original := "CASE_Z=last" + suffix + "\r\nCASE_Y=prior" + suffix + "\n"
	_, excerpts, err := prepareRetainedSource(sourceFixture(t, "", []any{
		map[string]any{"kind": "committed_entry", "generation": 1, "operation_id": "old-op",
			"user_data": []any{map[string]any{"type": "text", "text": original}}},
	}), false)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := SealRetainedSummary("summary narrative", excerpts)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Retained []map[string]json.RawMessage `json:"retained_source_data"`
	}
	if err := json.Unmarshal([]byte(sealed), &envelope); err != nil || len(envelope.Retained) != 1 || len(envelope.Retained[0]["common_line_suffix"]) == 0 {
		t.Fatal("repeated exact suffix was not selected for sealed storage")
	}
	priorCycle, carried, err := prepareRetainedSource(sourceFixture(t, sealed, []any{}), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(carried) != 1 || carried[0].Text != original || !strings.Contains(carried[0].Source, "old-op") {
		t.Fatalf("host seal did not carry exact source provenance: %#v", carried)
	}
	var prior map[string]any
	if err := json.Unmarshal([]byte(priorCycle), &prior); err != nil {
		t.Fatal(err)
	}
	if prior["prior_summary"] != "summary narrative" {
		t.Fatalf("summarizer received envelope instead of narrative: %#v", prior["prior_summary"])
	}
	_, legacy, err := prepareRetainedSource(sourceFixture(t, sealed, []any{}), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy) != 1 || legacy[0].Text != sealed || legacy[0].Source == carried[0].Source {
		t.Fatal("model-authored JSON was trusted as a host-sealed envelope")
	}
}

func sourceFixture(t *testing.T, prior string, rows []any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"prior_summary": prior, "removed_source_data": rows, "summarized_turns": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
