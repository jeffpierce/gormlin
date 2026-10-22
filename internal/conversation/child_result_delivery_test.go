package conversation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func flatChildTranscript() *seam.Content {
	use := func(id string) seam.ContentBlock {
		return seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: seam.OpaqueID(id), Name: "exec", Arguments: json.RawMessage(`{"command":"go build ./..."}`)}}
	}
	res := func(id, text string) seam.ContentBlock {
		return seam.ContentBlock{Type: seam.ContentBlockToolResult, Data: json.RawMessage(`{"stdout":"` + text + `"}`),
			ToolResult: &seam.ToolResult{ToolCallID: seam.OpaqueID(id), Content: seam.TextContent(strings.Repeat(text, 40))}}
	}
	text := func(s string) seam.ContentBlock { return seam.ContentBlock{Type: seam.ContentBlockText, Text: s} }
	return &seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockReasoning, Text: "thinking about the build"}, text("Starting."), use("t1"), res("t1", "build output "),
		{Type: seam.ContentBlockReasoning, Text: "more thinking"}, text("Found it."), use("t2"), res("t2", "test output "),
		{Type: seam.ContentBlockReasoning, Text: "wrapping up"}, text("FINAL part A. "), text("FINAL part B."),
	}}
}

func childObservation(outcome seam.Outcome, response *seam.Content) seam.ChildResultObservation {
	return seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result-1", ReceiptID: "receipt-1", ChildWorkOriginID: "origin-1",
		Child: seam.ConversationCoordinate{ConversationID: "child-conv"}, Parent: seam.ConversationCoordinate{ConversationID: "parent-conv"},
		Source: seam.ChildResultSource{Kind: childSourceProvider, OperationID: "op-1", ReceiptID: "src-1"}, Outcome: outcome, Response: response}
}

func deliveredOf(t *testing.T, obs seam.ChildResultObservation) (deliveredChildResult, string) {
	t.Helper()
	content, _, err := childResultInput(obs)
	if err != nil || len(content.Blocks) != 1 {
		t.Fatalf("childResultInput: %v blocks=%d", err, len(content.Blocks))
	}
	var env struct {
		SchemaVersion string               `json:"schema_version"`
		Observation   deliveredChildResult `json:"observation"`
	}
	if err = json.Unmarshal([]byte(content.Blocks[0].Text), &env); err != nil || env.SchemaVersion != seam.ChildResultInputSchema {
		t.Fatalf("delivered payload does not decode: %v", err)
	}
	return env.Observation, content.Blocks[0].Text
}

// A multi-turn child transcript with tool calls delivers only its last
// assistant text plus counts; the stored observation still holds everything.
func TestChildDeliveryCarriesOnlyFinalText(t *testing.T) {
	obs := childObservation(seam.OutcomeCompleted, flatChildTranscript())
	stored, _ := json.Marshal(obs)
	got, text := deliveredOf(t, obs)
	if got.Response == nil || len(got.Response.Blocks) != 2 || got.Response.Blocks[0].Text != "FINAL part A. " || got.Response.Blocks[1].Text != "FINAL part B." {
		t.Fatalf("response=%+v", got.Response)
	}
	for _, banned := range []string{`"type":"tool_use"`, `"type":"tool_result"`, `"type":"reasoning"`, "tool_call_id", "go build", "build output", "thinking about"} {
		if strings.Contains(text, banned) {
			t.Errorf("delivered payload still contains %q", banned)
		}
	}
	tr := got.Transcript
	if tr.Blocks != 11 || tr.ToolCalls != 2 || tr.ToolResults != 2 || tr.ReasoningBlocks != 3 || tr.FinalText != "present" || !tr.Elided || tr.DeliveredBlocks != 2 ||
		tr.TranscriptBytes == 0 || tr.FullTranscript.ResultID != "result-1" || tr.FullTranscript.ChildConversationID != "child-conv" {
		t.Errorf("summary=%+v", tr)
	}
	after, _ := json.Marshal(obs)
	if string(after) != string(stored) || len(obs.Response.Blocks) != 11 {
		t.Error("shaping mutated the stored observation")
	}
	legacy, err := legacyChildResultInput(obs)
	if err != nil || !strings.Contains(legacy.Blocks[0].Text, "tool_result") || len(legacy.Blocks[0].Text) <= len(text) {
		t.Errorf("legacy payload must stay the full transcript for old publications: %v", err)
	}
	if dir := os.Getenv("GORMLIN_LEAF_R_DUMP"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "before.json"), []byte(legacy.Blocks[0].Text), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "after.json"), []byte(text), 0o644)
	}
}

func TestChildDeliveryUsesCanonicalProviderReportReference(t *testing.T) {
	response := &seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, ProviderItemID: "commentary-a", Text: "I will check the timer."},
		{Type: seam.ContentBlockText, ProviderItemID: "commentary-b", Text: "The timer is still running."},
		{Type: seam.ContentBlockText, ProviderItemID: "final", ProviderPhase: "final_answer", Text: "CHAIN-CHILD-48-MAPLE-6211"},
	}}
	ref := &seam.AssistantReportReference{Kind: seam.AssistantReportProviderItems, ProviderItemIDs: []string{"final"}}
	selected, err := childreport.AssistantReportContent(&seam.Result{Response: response, FinalAssistantReport: ref})
	if err != nil {
		t.Fatal(err)
	}
	obs := childObservation(seam.OutcomeCompleted, response)
	obs.FinalAssistantReport, obs.FinalAssistantContent = ref, selected
	delivered, payload := deliveredOf(t, obs)
	if delivered.Response == nil || len(delivered.Response.Blocks) != 1 || delivered.Response.Blocks[0].Text != "CHAIN-CHILD-48-MAPLE-6211" {
		t.Fatalf("delivered report=%+v", delivered.Response)
	}
	for _, leaked := range []string{"I will check the timer", "The timer is still running", "provider_item_id", "final_assistant_content"} {
		if strings.Contains(payload, leaked) {
			t.Errorf("delivery leaked %q", leaked)
		}
	}
	if len(obs.Response.Blocks) != 3 || obs.FinalAssistantReport == nil || obs.FinalAssistantContent == nil {
		t.Fatal("shaping mutated the retained full child observation")
	}
}

// A long worker (many tool rounds) costs the parent a few hundred bytes of
// elision counts, not the transcript.
func TestChildDeliveryShrinksLongTranscript(t *testing.T) {
	var blocks []seam.ContentBlock
	for i := 0; i < 60; i++ {
		id := seam.OpaqueID(strings.Repeat("c", 8) + string(rune('a'+i%26)))
		body := strings.Repeat("line of tool output\n", 200)
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: strings.Repeat("reasoning ", 100)},
			seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: id, Name: "exec", Arguments: json.RawMessage(`{"command":"x"}`)}},
			seam.ContentBlock{Type: seam.ContentBlockToolResult, Data: json.RawMessage(`"` + strings.ReplaceAll(body, "\n", "\\n") + `"`), ToolResult: &seam.ToolResult{ToolCallID: id, Content: seam.TextContent(body)}})
	}
	blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: "Done: 3 files changed, build clean."})
	obs := childObservation(seam.OutcomeCompleted, &seam.Content{Blocks: blocks})
	legacy, err := legacyChildResultInput(obs)
	got, text := deliveredOf(t, obs)
	if err != nil || got.Transcript.ToolCalls != 60 || got.Transcript.FinalText != "present" || len(text)*50 > len(legacy.Blocks[0].Text) {
		t.Fatalf("legacy=%d delivered=%d err=%v summary=%+v", len(legacy.Blocks[0].Text), len(text), err, got.Transcript)
	}
	t.Logf("legacy_input_bytes=%d delivered_input_bytes=%d", len(legacy.Blocks[0].Text), len(text))
}

// A child that ends without final text never reads as an empty success.
func TestChildDeliveryReportsAbsentFinalText(t *testing.T) {
	blocks := flatChildTranscript().Blocks[:8] // ends on a tool_result
	for _, c := range []struct {
		name    string
		outcome seam.Outcome
		resp    *seam.Content
		want    string
	}{
		{"completed ending on tool result", seam.OutcomeCompleted, &seam.Content{Blocks: blocks}, "absent"},
		{"failed without content", seam.OutcomeFailed, nil, "absent"},
		{"cancelled with only host notice", seam.OutcomeCancelled, &seam.Content{Blocks: append(append([]seam.ContentBlock(nil), blocks...), seam.ContentBlock{Type: seam.ContentBlockText, Text: "\n\nThis turn was stopped before it finished."})}, "partial"},
	} {
		obs := childObservation(c.outcome, c.resp)
		if c.outcome == seam.OutcomeFailed {
			obs.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "provider exploded"}
		}
		got, text := deliveredOf(t, obs)
		if got.Transcript.FinalText != c.want || got.Transcript.FinalTextNote == "" || got.Outcome != c.outcome {
			t.Errorf("%s: final_text=%q note=%q outcome=%s", c.name, got.Transcript.FinalText, got.Transcript.FinalTextNote, got.Outcome)
		}
		if c.want == "absent" && got.Response != nil {
			t.Errorf("%s: absent final text must omit response, got %+v", c.name, got.Response)
		}
		if c.outcome == seam.OutcomeFailed && (got.Error == nil || !strings.Contains(text, "provider exploded")) {
			t.Errorf("%s: error cause missing from delivery", c.name)
		}
	}
}
