package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAI's two context-window rejection shapes must both reach the host as
// the one typed ERR-CONTEXT-OVERFLOW, with the stated numbers and without
// the provider's message text.
func TestContextLengthExceededIsOneTypedOverflow(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: RouteType, VendorModelID: "gpt-4.1", ExecutionMode: seam.ExecutionModeOrdinary}
	body := `{"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 130512 tokens. Please reduce the length of the messages.","type":"invalid_request_error","param":"messages","code":"context_length_exceeded"}}`
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 400, Header: http.Header{"X-Request-Id": []string{"req_overflow"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	adapter, err := NewAdapter(binding, "https://api.openai.com", client, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Binding: binding,
		Command:    seam.SendCommand{ModelBindingID: binding.ModelBindingID, Input: seam.TextContent("hello")},
		Credential: testCredential{}}, &recordingSink{})
	overflow, ok := seam.ContextOverflowOf(out.Failure, err)
	if !ok || overflow.LimitTokens == nil || *overflow.LimitTokens != 128000 || overflow.RequestedTokens == nil ||
		*overflow.RequestedTokens != 130512 || out.Evidence[0].ProviderErrorCode != contextLengthExceeded ||
		strings.Contains(out.Failure.Message, "Please reduce") {
		t.Fatalf("HTTP 400 overflow: ok=%v overflow=%+v failure=%+v err=%v", ok, overflow, out.Failure, err)
	}

	stream := "data: {\"type\":\"response.created\",\"response\":{\"status\":\"in_progress\"}}\n\n" +
		"data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":\"context_length_exceeded\"," +
		"\"message\":\"Your input exceeds the context window of this model. Please adjust your input and try again.\"}}}\n\n"
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{Stream: true}}
	out, err = (&Adapter{}).responses(context.Background(), req, &recordingSink{}, strings.NewReader(stream), seam.DispatchOutcome{})
	overflow, ok = seam.ContextOverflowOf(out.Failure, err)
	if !ok || overflow.LimitTokens != nil || out.Failure.Code != seam.CodeContextOverflow {
		t.Fatalf("streamed response.failed overflow: ok=%v overflow=%+v failure=%+v err=%v", ok, overflow, out.Failure, err)
	}
}
