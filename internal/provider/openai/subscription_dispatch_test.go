package openai

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSubscriptionDispatchUsesResponsesTransport(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "subscription",
		RouteTypeID: SubscriptionRouteType, VendorModelID: "gpt-6.3-astra", ExecutionMode: seam.ExecutionModeOrdinary}
	stream := "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"function_call\",\"namespace\":\"gormlin\",\"name\":\"clock\",\"call_id\":\"call_1\",\"arguments\":\"{}\"}]}}\n\ndata: [DONE]\n\n"
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.openai.com/v1/responses" {
			t.Fatalf("endpoint: %s", r.URL)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if string(body["stream"]) != "true" || string(body["store"]) != "false" || !strings.Contains(string(body["tools"]), `"type":"namespace"`) {
			t.Fatalf("wire: %s", raw)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(stream))}, nil
	})}
	defs := func() []seam.ToolDefinition {
		return []seam.ToolDefinition{{Name: "clock", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	}
	adapter, err := NewSubscriptionAdapter(binding, "https://api.openai.com", client, defs, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: "binding", ConversationID: "conversation", Stream: true}, Credential: testCredential{}}
	sink := &recordingSink{}
	if _, err := adapter.Dispatch(context.Background(), req, sink); err == nil {
		t.Fatal("API credential admitted to subscription route")
	}
	req.Credential = subscriptionFixtureCredential{}
	out, err := adapter.Dispatch(context.Background(), req, sink)
	if err != nil || out.TerminalEventType != seam.StreamMessageCompleted || len(out.ToolCalls) != 1 || out.ToolCalls[0].ID != "call_1" {
		t.Fatalf("outcome: %#v %v", out, err)
	}
}
