package contextplan

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRetainedSourceLiftsOnlyExactSpansAndLeavesReasoningForSummary(t *testing.T) {
	userRecords := "CASE_A=alpha — exact shared observation\r\nCASE_B=βeta — exact shared observation\n"
	reasoning := "CASE_999=internal reasoning must be summarized, not retained verbatim"
	humanMention := "I was reasoning about item 314; this is still user text."
	canonical := sourceFixture(t, "", []any{
		map[string]any{"kind": "committed_entry", "generation": 7, "operation_id": "op-7",
			"user_data":      []any{map[string]any{"type": "text", "text": userRecords}, map[string]any{"type": "text", "text": humanMention}},
			"assistant_data": []any{map[string]any{"type": "reasoning", "text": reasoning}}},
		[]any{map[string]any{"sequence": 12, "role": "user", "quoted_data": []any{map[string]any{"type": "text", "text": "ROW_A=one\r\nROW_B=two — exact suffix\r\n"}}}},
	})

	prepared, retained, dropped, err := prepareRetainedSource(canonical, false)
	if err != nil || dropped != nil {
		t.Fatal(err, dropped)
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
	if len(entry.User) != 2 || entry.User[0].Text != "⟦R1: CASE_A=alpha⟧ — exact shared observation\r\n⟦R2: CASE_B=βeta⟧ — exact shared observation\n" {
		t.Fatalf("record view = %q", entry.User[0].Text)
	}
	if entry.User[1].Text != "I was reasoning about item ⟦R3: 314⟧; this is still user text." {
		t.Fatalf("prose around one number was not kept in place: %q", entry.User[1].Text)
	}
	if len(entry.Assistant) != 1 || entry.Assistant[0].Text != reasoning || entry.Assistant[0].Type != "reasoning" {
		t.Fatal("reasoning block was changed or removed from summary input")
	}
	var turns []struct {
		Quoted []struct {
			Text string `json:"text"`
		} `json:"quoted_data"`
	}
	if err := json.Unmarshal(source.Rows[1], &turns); err != nil || len(turns) != 1 || len(turns[0].Quoted) != 1 || turns[0].Quoted[0].Text != "⟦R4⟧ — exact suffix\r\n" {
		t.Fatalf("sourceTurns array records were not prepared for summary: %s", source.Rows[1])
	}
	want := []string{"CASE_A=alpha", "CASE_B=βeta", "314", "ROW_A=one\r\nROW_B=two"}
	if len(retained) != len(want) {
		t.Fatalf("retained %d excerpts, want %d: %#v", len(retained), len(want), retained)
	}
	for i, excerpt := range retained {
		if excerpt.ID != i+1 || excerpt.Text != want[i] || !strings.HasPrefix(excerpt.Part, "bytes:") {
			t.Fatalf("excerpt %d = %#v, want id %d text %q", i, excerpt, i+1, want[i])
		}
	}
	if retained[2].Part != "bytes:27-30" || humanMention[27:30] != "314" {
		t.Fatalf("span coordinate does not name its bytes: %q", retained[2].Part)
	}
	joined := ""
	for _, excerpt := range retained {
		joined += excerpt.coordinate() + "\n" + excerpt.Text + "\n"
	}
	if strings.Contains(joined, "CASE_999") {
		t.Fatal("reasoning content appeared in the retained excerpts")
	}
	if !strings.Contains(joined, "generation=7") || !strings.Contains(joined, `operation_id="op-7"`) ||
		!strings.Contains(joined, `role="user"`) || !strings.Contains(joined, "sequence=12") ||
		!strings.Contains(joined, `type="text"`) {
		t.Fatal("excerpt coordinates omitted original entry, turn, or block metadata")
	}
}

func TestRetainedSourceWalksQuotedToolBlocksByField(t *testing.T) {
	output := `{"exit_code":0,"stdout":"1\n2\n3\n","status":"completed"}`
	block, _ := json.Marshal(map[string]any{"type": "tool_result", "tool_result": map[string]any{
		"tool_call_id": "call_9f3a", "is_error": false,
		"content": map[string]any{"blocks": []any{map[string]any{"type": "text", "text": output}}}}})
	canonical := sourceFixture(t, "", []any{[]any{map[string]any{"sequence": 3, "role": "tool",
		"quoted_data": []any{map[string]any{"type": "quoted_structured_data", "text": string(block)}}}}})

	prepared, retained, _, err := prepareRetainedSource(canonical, false)
	if err != nil {
		t.Fatal(err)
	}
	var turns []struct {
		Quoted []struct {
			Text string `json:"text"`
		} `json:"quoted_data"`
	}
	var source struct {
		Rows []json.RawMessage `json:"removed_source_data"`
	}
	if json.Unmarshal([]byte(prepared), &source) != nil || json.Unmarshal(source.Rows[0], &turns) != nil {
		t.Fatal("prepared tool source is not JSON")
	}
	var view struct {
		Result struct {
			CallID  string `json:"tool_call_id"`
			Content struct {
				Blocks []struct {
					Text string `json:"text"`
				} `json:"blocks"`
			} `json:"content"`
			IsError bool `json:"is_error"`
		} `json:"tool_result"`
	}
	if err := json.Unmarshal([]byte(turns[0].Quoted[0].Text), &view); err != nil {
		t.Fatalf("tool block view is not JSON: %v", err)
	}
	// The block's keys are in its JSON order: content, is_error, tool_call_id.
	if view.Result.CallID != "⟦R3: call_9f3a⟧" || view.Result.Content.Blocks[0].Text != `{"exit_code":"⟦R1: 0⟧","stdout":"⟦R2⟧\n","status":"completed"}` {
		t.Fatalf("tool block fields were not retained by field: %s", turns[0].Quoted[0].Text)
	}
	got := []RetainedSourceExcerpt{}
	for _, excerpt := range retained {
		got = append(got, RetainedSourceExcerpt{ID: excerpt.ID, Part: excerpt.Part, Text: excerpt.Text})
	}
	inner := "json:/tool_result/content/blocks/0/text;"
	want := []RetainedSourceExcerpt{{ID: 1, Part: inner + "json:/exit_code", Text: "0"},
		{ID: 2, Part: inner + "json:/stdout;bytes:0-5", Text: "1\n2\n3"},
		{ID: 3, Part: "json:/tool_result/tool_call_id;bytes:0-9", Text: "call_9f3a"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tool excerpts = %#v", got)
	}
}

func TestRetainedSourceHostSealCarriesAndModelJSONCannotSelfQualify(t *testing.T) {
	suffix := " — exact repeated historical observation with unicode café, stable association, and enough shared content to justify compact storage"
	original := "```\nCASE_Z=last" + suffix + "\r\nCASE_Y=prior" + suffix + "\nCASE_X=older" + suffix + "\nCASE_W=oldest" + suffix + "\n```"
	_, excerpts, _, err := prepareRetainedSource(sourceFixture(t, "", []any{
		map[string]any{"kind": "committed_entry", "generation": 1, "operation_id": "old-op",
			"user_data": []any{map[string]any{"type": "text", "text": original}}},
	}), false)
	if err != nil || len(excerpts) != 1 || excerpts[0].Text != original {
		t.Fatalf("fenced block was not one excerpt: %v %#v", err, excerpts)
	}
	sealed, _, err := SealRetainedSummary("summary narrative ⟦R1⟧", excerpts, nil)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Retained []struct {
			Spans []map[string]json.RawMessage `json:"spans"`
		} `json:"retained_source_data"`
	}
	if err := json.Unmarshal([]byte(sealed), &envelope); err != nil || len(envelope.Retained) != 1 || len(envelope.Retained[0].Spans[0]["common_line_suffix"]) == 0 {
		t.Fatal("repeated exact suffix was not selected for sealed storage")
	}
	priorCycle, carried, _, err := prepareRetainedSource(sourceFixture(t, sealed, []any{
		map[string]any{"kind": "committed_entry", "generation": 2, "operation_id": "new-op",
			"user_data": []any{map[string]any{"type": "text", "text": "value 42"}}},
	}), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(carried) != 2 || carried[0].ID != 1 || carried[0].Text != original || !strings.Contains(carried[0].Source, "old-op") || carried[1].ID != 2 {
		t.Fatalf("host seal did not carry exact source provenance and ids: %#v", carried)
	}
	var prior map[string]any
	if err := json.Unmarshal([]byte(priorCycle), &prior); err != nil {
		t.Fatal(err)
	}
	if prior["prior_summary"] != "summary narrative ⟦R1⟧" || !strings.Contains(priorCycle, `value ⟦R2: 42⟧`) {
		t.Fatalf("summarizer received envelope or stale ids: %s", priorCycle)
	}
	_, legacy, _, err := prepareRetainedSource(sourceFixture(t, sealed, []any{}), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, excerpt := range legacy {
		if !strings.HasSuffix(excerpt.Source, "#prior_summary") || strings.Contains(excerpt.Source, "old-op") {
			t.Fatalf("model-authored JSON was trusted as a host-sealed envelope: %#v", excerpt)
		}
	}
}

func TestRetainedSourceReadsV1SealAndNumbersAfterIt(t *testing.T) {
	v1, _ := json.Marshal(map[string]any{"format": retainedEnvelopeFormatV1, "narrative": "old narrative",
		"retained_source_data": []any{map[string]any{"source": "sha256:old#removed_source_data[0].user_data[0].text#paragraph=1",
			"text": "OLD=1 whole paragraph", "text_sha256": textDigest("OLD=1 whole paragraph")}}})
	_, retained, dropped, err := prepareRetainedSource(sourceFixture(t, string(v1), []any{
		map[string]any{"kind": "committed_entry", "generation": 3, "operation_id": "op-3",
			"user_data": []any{map[string]any{"type": "text", "text": "build 977"}}},
	}), true)
	if err != nil || dropped != nil || len(retained) != 2 {
		t.Fatalf("v1 seal: %v %#v", err, retained)
	}
	if retained[0].ID != 1 || retained[0].Text != "OLD=1 whole paragraph" || retained[0].Part != "" || retained[1].ID != 2 || retained[1].Text != "977" {
		t.Fatalf("v1 excerpts were not numbered before new spans: %#v", retained)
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
