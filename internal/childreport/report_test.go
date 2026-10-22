package childreport

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFinalAssistantTurnAndUTF8Bound(t *testing.T) {
	turns := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "old"}}}},
		{Role: seam.WorkingTurnUser, Content: seam.TextContent("next")},
		{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: "hidden"}, {Type: seam.ContentBlockText, Text: "final"}}}},
	}}
	fallback := seam.TextContent("fallback")
	got, fromTurns := FinalAssistantText(&fallback, turns)
	if !fromTurns || got != "final" {
		t.Fatalf("got %q fromTurns=%v", got, fromTurns)
	}
	got, cut := BoundUTF8("ab🙂z", 4)
	if !cut || got != "ab" {
		t.Fatalf("invalid UTF-8 cut: %q truncated=%v", got, cut)
	}
}

func TestNativeFinalReportUsesExactProviderItemsAndPhase(t *testing.T) {
	response := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, ProviderItemID: "commentary-1", Text: "progress one"},
		{Type: seam.ContentBlockText, ProviderItemID: "commentary-2", Text: "progress two"},
		{Type: seam.ContentBlockText, ProviderItemID: "answer-1", ProviderPhase: "final_answer", Text: "designated answer"},
	}}
	result := &seam.Result{Response: &response, FinalAssistantReport: &seam.AssistantReportReference{
		Kind: seam.AssistantReportProviderItems, ProviderItemIDs: []string{"answer-1"},
	}}
	got, _ := FinalTextForResult(result)
	if got != "designated answer" {
		t.Fatalf("final report=%q", got)
	}
	response.Blocks[2].ProviderPhase = "commentary"
	result.Response = &response
	if got, _ = FinalTextForResult(result); got != "" {
		t.Fatalf("phase mismatch fell back to text: %q", got)
	}
}

func TestOrdinaryReportUsesExactWorkingTurnReference(t *testing.T) {
	turns := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("early commentary")},
		{Sequence: 2, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("final ordinary answer")},
	}}
	response := seam.TextContent("flattened commentary and final")
	sequence := uint64(2)
	result := &seam.Result{Response: &response, WorkingTurns: turns, FinalAssistantReport: &seam.AssistantReportReference{
		Kind: seam.AssistantReportWorkingTurn, WorkingTurnSequence: &sequence,
	}}
	if got, _ := FinalTextForResult(result); got != "final ordinary answer" {
		t.Fatalf("ordinary report=%q", got)
	}
}

func TestCompactProviderViewRepairsLegacyEnvelope(t *testing.T) {
	legacy, _ := json.Marshal(map[string]any{
		"schema_version": seam.ChildResultInputSchema,
		"observation": map[string]any{
			"result_id": "r1", "child": map[string]any{"conversation_id": "c1"}, "outcome": "completed",
			"response": seam.Content{Blocks: []seam.ContentBlock{
				{Type: seam.ContentBlockReasoning, Text: "private reasoning"},
				{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "t1", Name: "exec", Arguments: json.RawMessage(`{"command":"secret command"}`)}},
				{Type: seam.ContentBlockText, Text: "final answer"},
			}},
			"accepted_input": "must be removed",
		},
	})
	got := CompactProviderView(seam.TextContent(string(legacy)))
	text := got.Blocks[0].Text
	for _, forbidden := range []string{"private reasoning", "secret command", "accepted_input", "must be removed", "tool_use"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("legacy detail %q leaked: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "final answer") || !strings.Contains(text, "r1") {
		t.Fatalf("final report or pointer missing: %s", text)
	}
}

func TestCompactProviderViewBoundsLegacyMetadataAndHandlesCombinedInput(t *testing.T) {
	legacy, _ := json.Marshal(map[string]any{
		"schema_version": seam.ChildResultInputSchema,
		"observation": map[string]any{
			"result_id": "r2", "child": map[string]any{"conversation_id": "c2"}, "outcome": "failed",
			"response": seam.TextContent("final"),
			"error": map[string]any{"code": "failure", "message": strings.Repeat("secret-error-", 10000),
				"underlying_cause": map[string]any{"source": "provider", "type": "remote", "message": strings.Repeat("secret-cause-", 10000)}},
			"source": map[string]any{"kind": "provider", "operation_id": "op2", "receipt_id": "receipt2", "private_dump": strings.Repeat("secret-source-", 10000)},
		},
	})
	input := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "before"},
		{Type: seam.ContentBlockText, Text: string(legacy)},
		{Type: seam.ContentBlockText, Text: "after"},
	}}
	got := CompactProviderView(input)
	if len(got.Blocks) != 3 || got.Blocks[0].Text != "before" || got.Blocks[2].Text != "after" {
		t.Fatalf("combined content boundaries changed: %#v", got.Blocks)
	}
	projected := got.Blocks[1].Text
	if len(projected) > maxProviderProjectionBytes {
		t.Fatalf("projection size=%d", len(projected))
	}
	for _, marker := range []string{"secret-error-", "secret-cause-", "secret-source-"} {
		if strings.Count(projected, marker) > 100 {
			t.Fatalf("unbounded metadata %q leaked", marker)
		}
	}
	if strings.Contains(projected, "private_dump") {
		t.Fatal("unrecognized source field leaked")
	}
	if !strings.Contains(projected, "result_id") || !strings.Contains(projected, "c2") || !strings.Contains(projected, "failed") {
		t.Fatalf("retrieval metadata or outcome missing: %s", projected)
	}
}

func TestCompactProviderViewMalformedRecognizedEnvelopeIsExplicit(t *testing.T) {
	got := CompactProviderView(seam.TextContent(`{"schema_version":"` + seam.ChildResultInputSchema + `","observation":`))
	if len(got.Blocks) != 1 || !strings.Contains(got.Blocks[0].Text, "projection_error") || strings.Contains(got.Blocks[0].Text, "completed") {
		t.Fatalf("malformed envelope was not safely identified: %#v", got)
	}
}

func TestAssistantReportKeepsBoundedImageReferencesBesideText(t *testing.T) {
	sequence := uint64(7)
	operationID := seam.OpaqueID("subagent-operation")
	blocks := []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "A finished picture."}}
	for i := 0; i < MaxReportImages+2; i++ {
		hash := strings.Repeat("a", 64)
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockImage,
			URI: "gormlin-objects://sha256/aa/aa/" + hash, MediaType: "image/png", Size: 12,
			Filename: "finished.png", Data: json.RawMessage(`{"encoding":"base64","data":"image-bytes"}`),
			Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration,
				AccountID: "acct-image", Model: "gpt-chat", Generator: "gpt-image-2", RevisedPrompt: "a blue kite"}})
	}
	result := &seam.Result{Envelope: seam.Envelope{OperationID: operationID},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: sequence,
			Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: blocks}}}},
		FinalAssistantReport: &seam.AssistantReportReference{Kind: seam.AssistantReportWorkingTurn, WorkingTurnSequence: &sequence}}
	content, err := AssistantReportContent(result)
	if err != nil {
		t.Fatal(err)
	}
	if len(content.Blocks) != MaxReportImages+1 || textBlocks(*content) != "A finished picture." {
		t.Fatalf("report projection blocks=%d text=%q", len(content.Blocks), textBlocks(*content))
	}
	for _, image := range content.Blocks[1:] {
		if image.Type != seam.ContentBlockImage || image.Data != nil || image.URI == "" || image.Generated == nil || image.Generated.SourceOperationID != operationID {
			t.Fatalf("image reference was not detached or annotated: %+v", image)
		}
	}

	observation := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, Source: seam.ChildResultSource{OperationID: operationID},
		Outcome: seam.OutcomeCompleted, FinalAssistantReport: result.FinalAssistantReport, FinalAssistantContent: content}
	input, err := json.Marshal(struct {
		SchemaVersion string                      `json:"schema_version"`
		Observation   seam.ChildResultObservation `json:"observation"`
	}{seam.ChildResultInputSchema, observation})
	if err != nil {
		t.Fatal(err)
	}
	projected := CompactProviderView(seam.TextContent(string(input)))
	if len(projected.Blocks) != MaxReportImages+1 {
		t.Fatalf("provider projection has %d blocks; want JSON plus %d image refs", len(projected.Blocks), MaxReportImages)
	}
	for _, image := range projected.Blocks[1:] {
		if image.Type != seam.ContentBlockImage || image.Data != nil {
			t.Fatalf("provider projection carried image bytes or lost image type: %+v", image)
		}
	}
}
