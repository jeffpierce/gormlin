package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recordingSink struct{ events []seam.StreamEvent }

func (s *recordingSink) Emit(event seam.StreamEvent) error {
	s.events = append(s.events, event)
	return nil
}

type testCredential struct{}

func (testCredential) ReferenceID() seam.CredentialReferenceID { return "test" }
func (testCredential) Generation() int64                       { return 1 }
func (testCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }
func (testCredential) Apply(req *http.Request) error {
	req.Header.Set("Authorization", "Bearer test")
	return nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestResponsesWirePreservesModelEffortAndToolHistory(t *testing.T) {
	prepared := `{"model":"gpt-5.6-luna","stream":true,"temperature":1,"reasoning_effort":"medium",` +
		`"messages":[{"role":"system","content":"You are Prime"},{"role":"assistant","tool_calls":[{"id":"call_a","type":"function","function":{"name":"clock","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_a","content":"12:00"},{"role":"user","content":"hello"}],` +
		`"tools":[{"type":"function","function":{"name":"clock","description":"Read time","parameters":{"type":"object"}}}]}`
	raw, err := encodeResponsesRequest([]byte(prepared))
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if _, found := body["temperature"]; found {
		t.Fatal("reasoning request included unsupported temperature")
	}
	if _, found := body["messages"]; found {
		t.Fatal("chat messages leaked into responses request")
	}
	if string(body["reasoning"]) != `{"effort":"medium","summary":"auto"}` || string(body["model"]) != `"gpt-5.6-luna"` {
		t.Fatalf("model or effort changed: %s", raw)
	}
	if string(body["include"]) != `["reasoning.encrypted_content"]` {
		t.Fatalf("encrypted reasoning continuation was not requested: %s", raw)
	}
	var input []map[string]any
	if err := json.Unmarshal(body["input"], &input); err != nil {
		t.Fatal(err)
	}
	if len(input) != 4 || input[1]["type"] != "function_call" || input[2]["type"] != "function_call_output" || input[2]["call_id"] != "call_a" {
		t.Fatalf("history call pairing changed: %#v", input)
	}
}

func TestResponsesStreamCarriesTextToolAndUsage(t *testing.T) {
	stream := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hi\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[" +
		"{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"Hi\"}]} ," +
		"{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"clock\",\"arguments\":\"{}\"}]," +
		"\"usage\":{\"input_tokens\":4,\"output_tokens\":5,\"total_tokens\":9,\"input_tokens_details\":{\"cached_tokens\":2}}}}\n\n" +
		"data: [DONE]\n\n"
	sink := &recordingSink{}
	req := seam.DispatchRequest{Command: seam.SendCommand{Stream: true}}
	out, err := (&Adapter{}).responses(context.Background(), req, sink, strings.NewReader(stream), seam.DispatchOutcome{})
	if err != nil {
		t.Fatal(err)
	}
	if out.StopReason != seam.StopReasonToolUse || len(out.ToolCalls) != 1 || out.ToolCalls[0].Name != "clock" || out.Usage == nil {
		t.Fatalf("lost response parts: %#v", out)
	}
	if len(sink.events) != 3 || sink.events[0].Sequence != 1 || sink.events[1].Sequence != 2 || sink.events[2].Sequence != 3 || sink.events[2].EventType != seam.StreamMessageCompleted {
		t.Fatalf("stream event order: %#v", sink.events)
	}
}

func TestResponsesStreamDisplaysProviderReasoningSummaryAndRetainsIt(t *testing.T) {
	stream := "data: {\"type\":\"response.reasoning_summary_text.delta\",\"item_id\":\"rs_live\",\"delta\":\"plan \"}\n\n" +
		"data: {\"type\":\"response.reasoning_summary_text.delta\",\"item_id\":\"rs_live\",\"delta\":\"step\"}\n\n" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"done\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[" +
		"{\"id\":\"rs_live\",\"type\":\"reasoning\",\"summary\":[{\"type\":\"summary_text\",\"text\":\"plan \"},{\"type\":\"summary_text\",\"text\":\"step\"}],\"encrypted_content\":\"opaque\"}," +
		"{\"id\":\"msg_live\",\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"done\"}]}]}}\n\n" +
		"data: [DONE]\n\n"
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: RouteType, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{Stream: true}}
	sink := &recordingSink{}
	out, err := (&Adapter{}).responses(context.Background(), req, sink, strings.NewReader(stream), seam.DispatchOutcome{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sink.events) != 4 || sink.events[0].EventType != seam.StreamReasoningDelta || sink.events[1].EventType != seam.StreamReasoningDelta ||
		sink.events[2].EventType != seam.StreamContentDelta || sink.events[3].EventType != seam.StreamMessageCompleted {
		t.Fatalf("unexpected stream event sequence: %#v", sink.events)
	}
	if out.AssistantContent == nil || len(out.AssistantContent.Blocks) != 2 || out.AssistantContent.Blocks[0].Text != "plan step" ||
		out.AssistantContent.Blocks[0].ProviderPart == nil || out.AssistantContent.Blocks[0].ProviderPart.Signature != "opaque" {
		t.Fatalf("provider summary/opaque continuation not retained: %#v", out.AssistantContent)
	}
	if got := sink.events[0].Delta.Blocks[0]; got.Text != "plan " || got.ProviderItemID != "rs_live" {
		t.Fatalf("summary delta lost provider item identity: %+v", got)
	}
}

func TestResponsesEncryptedReasoningIsCanonicalAndReplayedInScope(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: RouteType, VendorModelID: "gpt-5.6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	response := `{"status":"completed","output":[` +
		`{"id":"rs_1","type":"reasoning","summary":[{"type":"summary_text","text":"plan "},{"type":"summary_text","text":"step"}],"encrypted_content":"sealed-token"},` +
		`{"id":"msg_1","type":"message","content":[{"type":"output_text","text":"done"}]}]}`
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID,
		Input: seam.TextContent("next"), MessageID: "message", Stream: false}}
	out, err := (&Adapter{}).responses(context.Background(), req, &recordingSink{}, strings.NewReader(response), seam.DispatchOutcome{})
	if err != nil || out.AssistantContent == nil || len(out.AssistantContent.Blocks) != 2 {
		t.Fatalf("reasoning continuation not captured: outcome=%+v err=%v", out, err)
	}
	reasoning := out.AssistantContent.Blocks[0]
	if reasoning.Type != seam.ContentBlockReasoning || reasoning.ProviderItemID != "rs_1" || reasoning.Text != "plan step" ||
		reasoning.ProviderPart == nil || reasoning.ProviderPart.Format != seam.OpenAIEncryptedReasoningV1 ||
		reasoning.ProviderPart.Signature != "sealed-token" || string(reasoning.Data) != `[{"type":"summary_text","text":"plan "},{"type":"summary_text","text":"step"}]` {
		t.Fatalf("reasoning item was flattened or changed: %#v", reasoning)
	}
	// The canonical assistant content is the durable payload. A JSON reload
	// must retain the provider summary and opaque, route-bound continuation.
	durable, err := json.Marshal(*out.AssistantContent)
	if err != nil {
		t.Fatal(err)
	}
	var answer seam.Content
	if err := json.Unmarshal(durable, &answer); err != nil {
		t.Fatal(err)
	}
	if len(answer.Blocks) != 2 || answer.Blocks[0].Text != "plan step" || answer.Blocks[0].ProviderPart == nil ||
		answer.Blocks[0].ProviderPart.Signature != "sealed-token" || string(answer.Blocks[0].Data) != `[{"type":"summary_text","text":"plan "},{"type":"summary_text","text":"step"}]` {
		t.Fatalf("reasoning summary/continuation changed across serialized reload: %s %#v", durable, answer.Blocks)
	}
	req.History = seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("prior"), Response: &answer}}}
	prepared, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := encodeResponsesRequest(prepared)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Input []map[string]json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range body.Input {
		if string(item["type"]) != `"reasoning"` {
			continue
		}
		var native struct {
			ID               string                 `json:"id"`
			Type             string                 `json:"type"`
			EncryptedContent string                 `json:"encrypted_content"`
			Summary          []responsesSummaryPart `json:"summary"`
		}
		if json.Unmarshal(item["type"], &native.Type) == nil && json.Unmarshal(item["id"], &native.ID) == nil &&
			json.Unmarshal(item["encrypted_content"], &native.EncryptedContent) == nil && json.Unmarshal(item["summary"], &native.Summary) == nil {
			found = native.ID == "rs_1" && native.EncryptedContent == "sealed-token" && len(native.Summary) == 2 && native.Summary[0].Text == "plan " && native.Summary[1].Text == "step"
		}
	}
	if !found {
		t.Fatalf("native reasoning was not replayed: %s", encoded)
	}

	// Another account or model continues without the sealed reasoning: omitted (counted
	// for the Warn log), never sent; the text it separated is not run together.
	req.History.Entries[0].Response = &seam.Content{Blocks: append(append([]seam.ContentBlock{}, answer.Blocks...),
		answer.Blocks[0], seam.ContentBlock{Type: seam.ContentBlockText, Text: "more"})}
	for name, change := range map[string]func(*seam.BindingCoordinate){
		"account": func(b *seam.BindingCoordinate) { b.AccountID = "other-account" },
		"model":   func(b *seam.BindingCoordinate) { b.VendorModelID = "gpt-6-sol" },
	} {
		foreign := binding
		change(&foreign)
		req.Binding = foreign
		prepared, replay, err := encodeRequest(req, nil)
		if err != nil {
			t.Fatalf("%s switch refused instead of omitting foreign reasoning: %v", name, err)
		}
		encoded, err := encodeResponsesRequest(prepared)
		if err != nil {
			t.Fatal(err)
		}
		wire := string(encoded)
		if strings.Contains(wire, "sealed-token") || strings.Contains(wire, `"type":"reasoning"`) || !strings.Contains(wire, "prior") ||
			!strings.Contains(wire, `"done"`) || !strings.Contains(wire, `"more"`) || replay.omitted["foreign_target"] != 2 || replay.replayed != 0 {
			t.Fatalf("%s switch: foreign reasoning not omitted cleanly: replay=%+v body=%s", name, replay, encoded)
		}
	}
}

func TestResponsesReasoningReplayNormalizesEmptySummaryAndNeverSynthesizesText(t *testing.T) {
	item, err := normalizeResponsesInputItem([]byte(`{"type":"reasoning","encrypted_content":"sealed"}`))
	if err != nil {
		t.Fatal(err)
	}
	var normalized map[string]json.RawMessage
	if err := json.Unmarshal(item, &normalized); err != nil || string(normalized["summary"]) != `[]` {
		t.Fatalf("omitted reasoning summary did not normalize to an array: %s err=%v", item, err)
	}

	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: RouteType, VendorModelID: "gpt-5.6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	captured, err := responsesReasoningBlock("rs_empty", "sealed", nil, binding)
	if err != nil || string(captured.Data) != `[]` {
		t.Fatalf("omitted response summary did not persist as an empty array: block=%+v err=%v", captured, err)
	}
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID,
		Input: seam.TextContent("next"), MessageID: "message", Stream: false}}
	req.History = seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("prior"), Response: &seam.Content{
		Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: "summary text is not continuation data"}},
	}}}}
	prepared, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := encodeResponsesRequest(prepared)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "summary text is not continuation data") {
		t.Fatalf("reasoning summary was synthesized as user/assistant text: %s", encoded)
	}
}

func TestReasoningModelDispatchUsesResponsesEndpoint(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: RouteType, VendorModelID: "gpt-5.6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/v1/responses" || req.Header.Get("Authorization") != "Bearer test" {
			t.Errorf("wrong endpoint or credential: %s", req.URL)
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if _, hasTools := body["tools"]; !hasTools {
			t.Error("host tool missing from responses request")
		}
		if _, hasTemperature := body["temperature"]; hasTemperature {
			t.Error("reasoning request carried temperature")
		}
		response := `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"OK"}]}],"usage":{"input_tokens":3,"output_tokens":1}}`
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Request-Id": []string{"req_test"}},
			Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	adapter, err := NewAdapter(binding, "https://api.openai.com", client, func() []seam.ToolDefinition {
		return []seam.ToolDefinition{{Name: "clock", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	temp := 1.0
	sink := &recordingSink{}
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Binding: binding,
		Command:    seam.SendCommand{ModelBindingID: binding.ModelBindingID, Input: seam.TextContent("Reply OK")},
		Credential: testCredential{}, ReasoningEffort: "medium", Temperature: &temp}, sink)
	if err != nil || out.TerminalEventType != seam.StreamMessageCompleted || out.AssistantContent == nil {
		t.Fatalf("dispatch failed: outcome=%#v err=%v", out, err)
	}
}

func TestQuotaRejectionCarriesOnlyAllowlistedCode(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: RouteType, VendorModelID: "gpt-5.6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := `{"error":{"code":"insufficient_quota","message":"arbitrary provider body"}}`
		return &http.Response{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	adapter, err := NewAdapter(binding, "https://api.openai.com", client, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Binding: binding,
		Command:    seam.SendCommand{ModelBindingID: binding.ModelBindingID, Input: seam.TextContent("hello")},
		Credential: testCredential{}}, &recordingSink{})
	if err == nil || len(out.Evidence) != 1 || out.Evidence[0].ProviderErrorCode != "insufficient_quota" {
		t.Fatalf("quota category not retained as bounded evidence: outcome=%+v err=%v", out, err)
	}
}
