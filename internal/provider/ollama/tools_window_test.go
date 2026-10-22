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

// If Ollama reports a smaller runner after Gormlin requested the model's
// trained context, the tools are withheld and the visible notice names both
// windows instead of suggesting the operator configure a window already sent.
func TestDispatchWithholdsToolsTheRuntimeWindowCannotHold(t *testing.T) {
	var sentTools int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"m:latest","model":"m:latest"}]}`)
		case "/api/show":
			_, _ = io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"qwen3.context_length":262144}}`)
		case "/api/ps":
			_, _ = io.WriteString(w, `{"models":[{"name":"m:latest","model":"m:latest","context_length":4096}]}`)
		case "/api/chat":
			var body struct {
				Messages []json.RawMessage `json:"messages"`
				Tools    []json.RawMessage `json:"tools"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.Messages) == 0 {
				_, _ = io.WriteString(w, `{"done":true,"done_reason":"load"}`)
				return
			}
			sentTools = len(body.Tools)
			_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"4"},"done":true,"done_reason":"stop","prompt_eval_count":20,"eval_count":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: localRoute, RouteGeneration: 1, VendorModelID: "m:latest", ExecutionMode: seam.ExecutionModeOrdinary}
	a, err := NewAdapter(binding, server.URL, server.Client(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	schema := json.RawMessage(`{"type":"object","properties":{"text":{"type":"string","description":"` + strings.Repeat("x", 4000) + `"}}}`)
	definitions := []seam.ToolDefinition{{Name: "a", InputSchema: schema}, {Name: "b", InputSchema: schema}}
	req := seam.DispatchRequest{Binding: binding, Credential: localTestCredential{}, MaxTokens: 64,
		HostTools: &seam.HostToolControl{Definitions: definitions},
		Command:   seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary, Input: seam.TextContent("2+2?")}}
	out, err := a.Dispatch(context.Background(), req, &ollamaTestSink{})
	if err != nil || out.StopReason != seam.StopReasonEndTurn {
		t.Fatalf("dispatch: %+v %v", out, err)
	}
	withheld := out.HostToolsWithheld
	if sentTools != 0 || withheld == nil || withheld.WindowTokens != 4096 ||
		withheld.RequiredWindowTokens < 4*seam.EstimateToolDefinitionTokens(definitions) ||
		!strings.Contains(withheld.Notice, "Gormlin requested a 262,144-token window") ||
		!strings.Contains(withheld.Notice, "Ollama reported this request ran with 4,096 tokens") {
		t.Fatalf("tools sent=%d withheld=%+v", sentTools, withheld)
	}
	if a.HostToolsFit(seam.EstimateToolDefinitionTokens(definitions), withheld.RequiredWindowTokens) == false {
		t.Fatalf("required window %d does not fit the catalog", withheld.RequiredWindowTokens)
	}
}
