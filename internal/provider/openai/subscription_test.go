package openai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSubscriptionRequestAndFunctionRoundTrip(t *testing.T) {
	prepared := []byte(`{"model":"gpt-6.3-astra","stream":true,"max_completion_tokens":100,"temperature":1,
 "messages":[{"role":"system","content":"Keep state."},{"role":"user","content":"Read the clock."}],
 "tools":[{"type":"function","function":{"name":"clock","description":"Read time","parameters":{"type":"object"}}}]}`)
	body, err := encodeSubscriptionResponsesRequest(prepared)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"max_output_tokens", "temperature", "conversation", "previous_response_id", "messages"} {
		if _, ok := wire[forbidden]; ok {
			t.Fatalf("unsupported field %s", forbidden)
		}
	}
	if string(wire["store"]) != "false" || string(wire["stream"]) != "true" || wire["instructions"] != nil {
		t.Fatalf("wrong subscription envelope: %s", body)
	}
	var input []map[string]any
	if err := json.Unmarshal(wire["input"], &input); err != nil {
		t.Fatal(err)
	}
	if len(input) != 2 || input[0]["role"] != "developer" || input[0]["content"] != "Keep state." || input[1]["role"] != "user" {
		t.Fatalf("system item leaked: %s", wire["input"])
	}
	var tools []map[string]any
	if err := json.Unmarshal(wire["tools"], &tools); err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0]["type"] != "namespace" || tools[0]["name"] != "gormlin" {
		t.Fatalf("flat tools: %s", wire["tools"])
	}
	binding := seam.BindingCoordinate{RouteTypeID: SubscriptionRouteType}
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{Stream: true}}
	stream := "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"function_call\",\"namespace\":\"gormlin\",\"name\":\"clock\",\"call_id\":\"call_1\",\"arguments\":\"{}\"}]}}\n\ndata: [DONE]\n\n"
	sink := &recordingSink{}
	ctx := subscriptionToolContext(context.Background(), body)
	out, err := (&Adapter{}).responses(ctx, req, sink, strings.NewReader(stream), seam.DispatchOutcome{})
	if err != nil || len(out.ToolCalls) != 1 || out.ToolCalls[0].Name != "clock" || out.ToolCalls[0].ID != "call_1" {
		t.Fatalf("function call: %#v %v", out, err)
	}
	replay := []byte(`{"model":"gpt-6.3-astra","messages":[{"role":"assistant","responses_items":[{"type":"function_call","name":"clock","call_id":"call_1","arguments":"{}"}]},{"role":"tool","tool_call_id":"call_1","content":"12:00"}]}`)
	next, err := encodeSubscriptionResponsesRequest(replay)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(next), `"type":"function_call_output"`) || !strings.Contains(string(next), `"call_id":"call_1"`) || !strings.Contains(string(next), `"namespace":"gormlin"`) {
		t.Fatalf("call replay missing: %s", next)
	}
}

func TestSubscriptionStreamRejectsIncompleteMalformedAndQuota(t *testing.T) {
	body, _ := encodeSubscriptionResponsesRequest([]byte(`{"model":"gpt-6.3-astra","tools":[{"type":"function","function":{"name":"clock","parameters":{"type":"object"}}}]}`))
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{RouteTypeID: SubscriptionRouteType}, Command: seam.SendCommand{Stream: true}}
	fixtures := []string{
		"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"incomplete\"}}\n\n",
		"data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\"}}\n\n",
		"data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":\"subscription_sharing_usage_limit_exceeded\"}}}\n\n",
		"data: {broken}\n\n",
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"half\"}\n\n",
		"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"function_call\",\"namespace\":\"foreign\",\"name\":\"clock\",\"call_id\":\"c\",\"arguments\":\"{}\"}]}}\n\n",
	}
	for i, stream := range fixtures {
		sink := &recordingSink{}
		out, err := (&Adapter{}).responses(subscriptionToolContext(context.Background(), body), req, sink, strings.NewReader(stream), seam.DispatchOutcome{})
		if err == nil || out.TerminalEventType == seam.StreamMessageCompleted || len(out.ToolCalls) > 0 {
			t.Fatalf("fixture %d accepted: %#v %v", i, out, err)
		}
	}
}
