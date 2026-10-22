package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type testCredential struct{}

func (testCredential) ReferenceID() seam.CredentialReferenceID { return "test-ref" }
func (testCredential) Generation() int64                       { return 1 }
func (testCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }
func (testCredential) Apply(req *http.Request) error {
	req.Header.Set("x-test-credential", "present")
	return nil
}

type testSink struct{ events []seam.StreamEvent }

func (s *testSink) Emit(event seam.StreamEvent) error {
	s.events = append(s.events, event)
	return nil
}

func testBinding() seam.BindingCoordinate {
	return seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: RouteType, VendorModelID: "gemini-2", ExecutionMode: seam.ExecutionModeOrdinary}
}

func TestSignedEmptyTextIsRetainedOnWireReplay(t *testing.T) {
	binding := testBinding()
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary}, WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, ProviderPart: &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: binding, Signature: "sig"}}}}}}}}
	raw, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"text":""`)) {
		t.Fatalf("signed empty text was omitted: %s", raw)
	}
}

func TestSignedFunctionAndExplicitEmptyTextReplayPreserveUnionShape(t *testing.T) {
	binding := testBinding()
	call := seam.ToolCall{ID: "clock-call", IDSource: seam.ToolCallIDProvider, Name: "clock", Arguments: json.RawMessage(`{}`)}
	content := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolUse, ProviderPart: &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: binding, Signature: "sig"}, ToolCall: &call},
		{Type: seam.ContentBlockText, Text: ""},
	}}
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary}, WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnAssistant, Content: content}}}}
	raw, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wire wireRequest
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	parts := wire.Contents[0].Parts
	if len(parts) != 2 {
		t.Fatalf("parts = %#v, want signed function plus empty text", parts)
	}
	if parts[0].FunctionCall == nil || parts[0].ThoughtSignature != "sig" || parts[0].textPresent {
		t.Fatalf("signed function part was reshaped: %#v", parts[0])
	}
	if parts[1].Text != "" || !parts[1].textPresent || parts[1].FunctionCall != nil {
		t.Fatalf("empty text part was not explicit: %#v", parts[1])
	}
	var shape struct {
		Contents []struct {
			Parts []map[string]json.RawMessage `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Fatal(err)
	}
	if _, ok := shape.Contents[0].Parts[0]["text"]; ok {
		t.Fatalf("signature-only function call acquired synthetic text: %s", raw)
	}
	if text, ok := shape.Contents[0].Parts[1]["text"]; !ok || string(text) != `""` {
		t.Fatalf("empty canonical text was omitted or changed: %s", raw)
	}
}

func TestParallelToolResultsShareOneUserBatch(t *testing.T) {
	binding := testBinding()
	sequence := seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "a", IDSource: seam.ToolCallIDProvider, Name: "one", Arguments: json.RawMessage(`{}`)}}, {Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: "b", IDSource: seam.ToolCallIDProvider, Name: "two", Arguments: json.RawMessage(`{}`)}}}}},
		{Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "a", Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "one"}}}}}, {Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{ToolCallID: "b", Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "two"}}}}}}}},
	}}
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary}, WorkingTurns: &sequence}
	raw, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wire wireRequest
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Contents) != 2 || len(wire.Contents[1].Parts) != 2 {
		t.Fatalf("parallel results were split: %#v", wire.Contents)
	}
}

func TestUnsupportedResponsePartIsRejected(t *testing.T) {
	req := seam.DispatchRequest{Command: seam.SendCommand{MessageID: "message"}, StreamID: "stream"}
	sink := &testSink{}
	raw := `{"candidates":[{"content":{"parts":[{"text":"visible","fileData":{"fileUri":"x"}}]},"finishReason":"STOP"}]}`
	_, _, _, err := decode(context.Background(), strings.NewReader(raw), req, sink, testBinding())
	if err == nil || !strings.Contains(err.Error(), "unsupported_response_part") {
		t.Fatalf("expected unsupported response part, got %v", err)
	}
}

func TestNullTextResponsePartIsRejected(t *testing.T) {
	req := seam.DispatchRequest{Command: seam.SendCommand{MessageID: "message"}, StreamID: "stream"}
	sink := &testSink{}
	raw := `{"candidates":[{"content":{"parts":[{"text":null}]},"finishReason":"STOP"}]}`
	_, _, _, err := decode(context.Background(), strings.NewReader(raw), req, sink, testBinding())
	if err == nil {
		t.Fatal("null text response part was accepted")
	}
}

func TestExplicitEmptyTextResponsePartIsRetained(t *testing.T) {
	req := seam.DispatchRequest{Command: seam.SendCommand{MessageID: "message"}, StreamID: "stream"}
	sink := &testSink{}
	raw := `{"candidates":[{"content":{"parts":[{"text":""}]},"finishReason":"STOP"}]}`
	out, _, _, err := decode(context.Background(), strings.NewReader(raw), req, sink, testBinding())
	if err != nil {
		t.Fatalf("explicit empty text part failed: %v", err)
	}
	if out.AssistantContent == nil || len(out.AssistantContent.Blocks) != 1 || out.AssistantContent.Blocks[0].Type != seam.ContentBlockText || out.AssistantContent.Blocks[0].Text != "" {
		t.Fatalf("empty text part was not retained canonically: %#v", out.AssistantContent)
	}
}

func TestStreamingToolResponseWithEmptyTextTailCompletes(t *testing.T) {
	req := seam.DispatchRequest{Command: seam.SendCommand{MessageID: "message", Stream: true}, StreamID: "stream"}
	sink := &testSink{}
	raw := "data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"clock\",\"args\":{}},\"thoughtSignature\":\"sig\"}]}}]}\n\ndata: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"\"}]},\"finishReason\":\"STOP\"}]}\n\n"
	out, _, _, err := decode(context.Background(), strings.NewReader(raw), req, sink, testBinding())
	if err != nil {
		t.Fatalf("streaming empty text tail failed: %v", err)
	}
	if out.TerminalEventType != seam.StreamMessageCompleted || out.AssistantContent == nil || len(out.AssistantContent.Blocks) != 2 {
		t.Fatalf("streaming tail did not complete with canonical parts: terminal=%q content=%#v", out.TerminalEventType, out.AssistantContent)
	}
}

func TestHTTPFailureEmitsFailedTerminal(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"hidden"}`))}, nil
	})}
	binding := testBinding()
	adapter, err := NewAdapter(binding, defaultBase, client, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sink := &testSink{}
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Binding: binding, Credential: testCredential{}, StreamID: "stream", Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary}}, sink)
	if err == nil || out.TerminalEventType != seam.StreamMessageFailed {
		t.Fatalf("expected failed terminal, outcome=%#v err=%v", out, err)
	}
	var status interface{ Status() int }
	if !errors.As(err, &status) || status.Status() != http.StatusUnauthorized {
		t.Fatalf("missing bounded HTTP status: %v", err)
	}
}

func TestUsageLeavesOutputUnknownWithoutThoughtCount(t *testing.T) {
	withoutThoughts := usageObservation(map[string]int64{"candidates_token_count": 10, "prompt_token_count": 2}, "id", true)
	if withoutThoughts.Counters.OutputTokens != nil || withoutThoughts.Complete {
		t.Fatalf("missing thought count became complete output: %#v", withoutThoughts)
	}
	withThoughts := usageObservation(map[string]int64{"candidates_token_count": 10, "thoughts_token_count": 3, "prompt_token_count": 2}, "id", true)
	if withThoughts.Counters.OutputTokens == nil || *withThoughts.Counters.OutputTokens != 13 || !withThoughts.Complete {
		t.Fatalf("thought-inclusive usage was not derived: %#v", withThoughts)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
