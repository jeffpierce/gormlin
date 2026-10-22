package ollama

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEncodeOmitForeignProviderPartKeepNeutralPayload(t *testing.T) {
	binding := seam.BindingCoordinate{
		ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: relayRoute, RouteGeneration: 1, VendorModelID: "model",
		ExecutionMode: seam.ExecutionModeOrdinary,
	}
	foreign := binding
	foreign.RouteTypeID, foreign.VendorModelID = "RT-GEMINI-API-GENERATE-CONTENT", "gemini-model"
	state := &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: foreign, Signature: "opaque"}
	call := seam.ToolCall{ID: "call-1", IDSource: seam.ToolCallIDProvider, Name: "clock", Arguments: json.RawMessage(`{}`), Index: 0}
	req := seam.DispatchRequest{
		Binding: binding,
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "prior", ProviderPart: state}}}},
			{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call, ProviderPart: state}}}},
		}},
		Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary},
	}
	a := &Adapter{binding: binding}
	raw, err := a.encode(req)
	if err != nil {
		t.Fatalf("encode() error = %v", err)
	}
	var got wireRequest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("encoded request is invalid JSON: %v", err)
	}
	if len(got.Messages) != 2 || got.Messages[0].Content != "prior" || len(got.Messages[1].ToolCalls) != 1 || got.Messages[1].ToolCalls[0].Function.Name != "clock" {
		t.Fatalf("neutral payload was not preserved: %#v", got.Messages)
	}
	if req.WorkingTurns.Turns[0].Content.Blocks[0].ProviderPart == nil || req.WorkingTurns.Turns[1].Content.Blocks[0].ProviderPart == nil {
		t.Fatal("encode mutated durable provider-part state")
	}
}

func TestEncodeOllamaThinkRequiresExactAdvertisedNativeValue(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: relayRoute, RouteGeneration: 1, VendorModelID: "qwen3:4b", ExecutionMode: seam.ExecutionModeOrdinary}
	model := &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{Thinking: &seam.ModelThinkingCapability{
		Supported: boolRef(true), Values: []seam.ModelThinkingValue{{Type: "boolean", Value: "false"}, {Type: "boolean", Value: "true"}},
		Default: &seam.ModelThinkingValue{Type: "boolean", Value: "true"},
	}}}
	req := seam.DispatchRequest{Binding: binding, RouteModel: model, ReasoningEffort: "medium",
		Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary}}
	a := &Adapter{binding: binding}
	assertThink := func(want any) {
		t.Helper()
		raw, err := a.encode(req)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		encoded, ok := got["think"]
		if want == nil {
			if ok {
				t.Fatalf("unadvertised think value encoded: %s", encoded)
			}
			return
		}
		var actual any
		if err := json.Unmarshal(encoded, &actual); err != nil || actual != want {
			t.Fatalf("think = %s, want %v (error %v)", encoded, want, err)
		}
	}
	decision := decideOllamaThink(req.ReasoningEffort, model)
	if decision.encoded || !decision.providerDefault || !decision.capabilityObserved || !decision.defaultObserved ||
		decision.defaultValueType != "boolean" || decision.defaultValue != true ||
		decision.cause != "requested_value_not_advertised" || decision.valueType != "" || decision.value != nil {
		t.Fatalf("unmatched explicit effort decision = %+v", decision)
	}
	assertThink(nil)
	req.ReasoningEffort = "false"
	assertThink(false)
	req.ReasoningEffort = "true"
	assertThink(true)
	model.Capabilities.Thinking.Values = []seam.ModelThinkingValue{{Type: "string", Value: "medium"}}
	req.ReasoningEffort = "medium"
	assertThink("medium")
}

func TestEncodeImageRequiresSelectedModelVisionAndUsesImagesArray(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: relayRoute, RouteGeneration: 1, VendorModelID: "vision-model", ExecutionMode: seam.ExecutionModeOrdinary}
	imageData, _ := json.Marshal(struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}{"base64", "aGVsbG8="})
	image := seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: "image/png", URI: "gormlin-objects://sha256/aa/bb/" + strings.Repeat("a", 64), Size: 5, Data: imageData}
	req := seam.DispatchRequest{Binding: binding,
		RouteModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: []string{"image"}}},
		Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary,
			Input: seam.Content{Blocks: []seam.ContentBlock{image}}}}
	a := &Adapter{binding: binding}
	raw, err := a.encode(req)
	if err != nil {
		t.Fatal(err)
	}
	var got wireRequest
	if err := json.Unmarshal(raw, &got); err != nil || len(got.Messages) != 1 || len(got.Messages[0].Images) != 1 {
		t.Fatalf("vision image was not encoded in Ollama images array: request=%s err=%v", raw, err)
	}
	var encoded string
	if err := json.Unmarshal(got.Messages[0].Images[0], &encoded); err != nil || encoded != "aGVsbG8=" {
		t.Fatalf("image bytes changed: %q, %v", encoded, err)
	}
	req.RouteModel.Capabilities.InputModalities = []string{"text"}
	if _, err := a.encode(req); err == nil || !strings.Contains(err.Error(), "unsupported_image_input") {
		t.Fatalf("reported text-only model was not refused: %v", err)
	}
	// Unknown support leaves Ollama as the authority: the image is sent.
	req.RouteModel.Capabilities.InputModalities = nil
	if raw, err := a.encode(req); err != nil || !strings.Contains(string(raw), `"images":["aGVsbG8="]`) {
		t.Fatalf("unknown image support was refused locally: request=%s err=%v", raw, err)
	}
}

// An OpenAI Responses turn stores reasoning as Data (its JSON summary, "[]"
// when empty) plus an encrypted ProviderPart; Claude redacted_thinking is
// encrypted bytes with no text. Moving that conversation onto Ollama must omit
// both, count them, and still send, keeping Ollama's own thinking.
func TestEncodeOmitsOpenAIEncryptedReasoningHistory(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: localRoute, RouteGeneration: 1, VendorModelID: "qwen3:4b", ExecutionMode: seam.ExecutionModeOrdinary}
	source := binding
	source.RouteTypeID, source.VendorModelID = "RT-OPENAI-API-HTTP", "gpt-6-luna"
	openAI := func(data, summary string) seam.ContentBlock {
		return seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: summary, ProviderItemID: "rs_1", Data: json.RawMessage(data),
			ProviderPart: &seam.ProviderPartState{Format: seam.OpenAIEncryptedReasoningV1, Binding: source, Signature: "encrypted"}}
	}
	redacted := seam.ContentBlock{Type: seam.ContentBlockReasoning, ProviderPart: &seam.ProviderPartState{Format: seam.AnthropicRedactedThinkingV1, Signature: "encrypted"}}
	response := seam.Content{Blocks: []seam.ContentBlock{openAI(`[]`, ""),
		openAI(`[{"type":"summary_text","text":"summary"}]`, "summary"), redacted, {Type: seam.ContentBlockText, Text: "answer"}}}
	native := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: "local thought"}, {Type: seam.ContentBlockText, Text: "local answer"}}}
	req := seam.DispatchRequest{Binding: binding, History: seam.Transcript{Entries: []seam.TranscriptEntry{
		{Input: seam.TextContent("q1"), Response: &response}, {Input: seam.TextContent("q2"), Response: &native}}},
		Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary, Input: seam.TextContent("q3")}}
	var omitted foreignReasoning
	raw, _, err := (&Adapter{binding: binding}).encodeWithPlan(req, false, &requestPlan{}, &omitted)
	if err != nil {
		t.Fatalf("encode() error = %v", err)
	}
	var got wireRequest
	if err := json.Unmarshal(raw, &got); err != nil || len(got.Messages) != 5 {
		t.Fatalf("encoded messages = %s, %v", raw, err)
	}
	if m := got.Messages[1]; m.Role != "assistant" || m.Content != "answer" || m.Thinking != "" {
		t.Fatalf("OpenAI turn = %#v", m)
	}
	if m := got.Messages[3]; m.Content != "local answer" || m.Thinking != "local thought" {
		t.Fatalf("native Ollama turn = %#v", m)
	}
	if omitted.omitted != 3 || omitted.openAIEncrypted != 2 || omitted.redactedThinking != 1 || len(omitted.sourceModels) != 1 || omitted.sourceModels[0] != "gpt-6-luna" {
		t.Fatalf("omission facts = %#v", omitted)
	}
}

func boolRef(value bool) *bool { return &value }

type ollamaTestSink struct{ events []seam.StreamEvent }

func (s *ollamaTestSink) Emit(event seam.StreamEvent) error {
	s.events = append(s.events, event)
	return nil
}

func TestDispatchEncodeFailureIsDefinitePreflight(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()
	binding := seam.BindingCoordinate{
		ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: relayRoute, RouteGeneration: 1, VendorModelID: "model",
		ExecutionMode: seam.ExecutionModeOrdinary,
	}
	a, err := NewAdapter(binding, server.URL, server.Client(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := seam.DispatchRequest{
		Binding:    binding,
		Credential: relayTestCredential{},
		RouteModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text"}}},
		Command: seam.SendCommand{
			ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary,
			Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockImage}}},
		},
	}
	sink := &ollamaTestSink{}
	out, err := a.Dispatch(context.Background(), req, sink)
	if err == nil || err.Error() != "ollama: unsupported_image_input" {
		t.Fatalf("Dispatch() error = %v", err)
	}
	// No terminal frame: a provider-phase terminal would hide the named
	// refusal behind "could not complete this request" (audit gap 15).
	if out.Started == nil || *out.Started || out.TerminalEventType != "" {
		t.Fatalf("preflight outcome = %#v", out)
	}
	if len(sink.events) != 0 {
		t.Fatalf("preflight events = %#v", sink.events)
	}
	if requests != 0 {
		t.Fatalf("preflight attempted %d HTTP requests", requests)
	}
}
