package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn Gormlin rejects after OpenAI produced (and counted) it must still hand
// the usage log the provider's final counters: cost, money limits and the
// context meter read them from this observation.
func TestRejectedResponsesTurnKeepsProviderFinalUsage(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: RouteType, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	terminal := `data: {"type":"response.incomplete","response":{"status":"incomplete","service_tier":"default",` +
		`"incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"function_call","call_id":"call_1",` +
		`"name":"fs","arguments":"{\"path\":\"notes"}],"usage":{"input_tokens":48211,"output_tokens":4096,"total_tokens":52307}}}` + "\n\n"
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(terminal))}, nil
	})}
	adapter, err := NewAdapter(binding, "https://api.openai.com", client, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	observer := &tierObserver{}
	_, err = adapter.Dispatch(context.Background(), seam.DispatchRequest{Binding: binding,
		Command:    seam.SendCommand{ModelBindingID: binding.ModelBindingID, Stream: true, Input: seam.TextContent("hi")},
		Credential: testCredential{}, UsageObserver: observer}, &recordingSink{})
	if err == nil {
		t.Fatal("truncated function call was accepted")
	}
	o := observer.observation
	if o.Counters.InputTokens == nil || *o.Counters.InputTokens != 48211 || o.Counters.OutputTokens == nil ||
		*o.Counters.OutputTokens != 4096 || !o.Complete || o.ObservedServiceTier != "default" ||
		o.Reason != "provider_final;gormlin_rejected:function_call_invalid" {
		t.Fatalf("rejected turn lost provider usage: %+v", o)
	}
}
