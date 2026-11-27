package openaicompat

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenRouter: SSE comment, reasoning under "reasoning", a tool call, and a final
// usage chunk that still carries a choice and a host-reported cost.
func TestOpenRouterShapedStream(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, ": OPENROUTER PROCESSING",
			`data: {"id":"gen-1","model":"anthropic/claude-served","choices":[{"index":0,"delta":{"role":"assistant","content":"","reasoning":"thinking "}}]}`,
			`data: {"id":"gen-1","model":"anthropic/claude-served","choices":[{"index":0,"delta":{"reasoning":"hard","content":"Hi"}}]}`,
			`data: {"id":"gen-1","model":"anthropic/claude-served","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":"}}]}}]}`,
			`data: {"id":"gen-1","model":"anthropic/claude-served","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"x\"}"}}]},"finish_reason":"tool_calls"}]}`,
			": OPENROUTER PROCESSING",
			`data: {"id":"gen-1","model":"anthropic/claude-served","choices":[{"index":0,"delta":{"content":""},"finish_reason":null}],"usage":{"prompt_tokens":12,"completion_tokens":7,"total_tokens":19,"cost":0.00042,"completion_tokens_details":{"reasoning_tokens":3}}}`,
			"data: [DONE]")
	})
	d := compatdialect.Dialect{ReasoningField: compatdialect.Declare(compatdialect.Reasoning), RequireParameters: compatdialect.Declare(compatdialect.True),
		TokenLimitParam: compatdialect.Declare(compatdialect.MaxTokens)}
	a, logs := newAdapter(t, h, compatdialect.KindOpenRouter, "OpenRouter", "openrouter/auto", d, true)
	out, sink, err := dispatch(a, true, 256)
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if out.StopReason != seam.StopReasonToolUse || len(out.ToolCalls) != 1 || string(out.ToolCalls[0].Arguments) != `{"q":"x"}` {
		t.Fatalf("outcome: %+v", out)
	}
	if got := sink.text(seam.StreamReasoningDelta); got != "thinking hard" {
		t.Fatalf("reasoning %q", got)
	}
	if got := sink.text(seam.StreamContentDelta); got != "Hi" {
		t.Fatalf("content %q", got)
	}
	var facts map[string]any
	_ = json.Unmarshal(out.Usage.Facts, &facts)
	if facts["host_reported_cost"] != 0.00042 || facts["prompt_tokens"] != float64(12) || facts["reasoning_tokens"] != float64(3) {
		t.Fatalf("usage facts: %v", facts)
	}
	req := h.requests[0]
	if req.path != "/v1/chat/completions" || req.auth != "Bearer sk-test-secret" {
		t.Fatalf("request path/auth: %+v", req)
	}
	if req.body["max_tokens"] != float64(256) || req.body["max_completion_tokens"] != nil {
		t.Fatalf("token param: %v", req.body)
	}
	if p, _ := req.body["provider"].(map[string]any); p["require_parameters"] != true {
		t.Fatalf("provider routing: %v", req.body["provider"])
	}
	if so, _ := req.body["stream_options"].(map[string]any); so["include_usage"] != true {
		t.Fatalf("stream_options: %v", req.body["stream_options"])
	}
	log := logs.String()
	mustContain(t, log, "msg=unit.end", "unit_kind=provider.openaicompat.attempt", "fields.host_routed=true", "fields.model=openrouter/auto", "served_model=anthropic/claude-served",
		"usage_source=chunk_with_choices", "counts.repair.sse_comment=2", "counts.repair.usage_with_choices=1", "dialect.reasoning_field=declared:reasoning",
		"dialect.model_listing=unknown:assumed", "base_url_host=127.0.0.1", "host_reported_cost=0.00042", "module=provider.openaicompat")
	mustNotContain(t, log, "sk-test-secret", "hello")
}

// Fireworks: reasoning_content, max_tokens, usage in a final empty-choices chunk.
func TestFireworksShapedStream(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`data: {"model":"accounts/fireworks/models/kimi","choices":[{"index":0,"delta":{"reasoning_content":"ponder"}}]}`,
			`data: {"model":"accounts/fireworks/models/kimi","choices":[{"index":0,"delta":{"content":"Answer"},"finish_reason":"stop"}]}`,
			`data: {"model":"accounts/fireworks/models/kimi","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
			"data: [DONE]")
	})
	d := compatdialect.Dialect{ReasoningField: compatdialect.Declare(compatdialect.ReasoningContent), TokenLimitParam: compatdialect.Declare(compatdialect.MaxTokens)}
	a, logs := newAdapter(t, h, compatdialect.KindFireworks, "Fireworks", "accounts/fireworks/models/kimi", d, false)
	out, sink, err := dispatch(a, true, 100)
	if err != nil || out.StopReason != seam.StopReasonEndTurn {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if sink.text(seam.StreamReasoningDelta) != "ponder" || sink.text(seam.StreamContentDelta) != "Answer" {
		t.Fatalf("events: %+v", sink.events)
	}
	if h.requests[0].body["max_tokens"] != float64(100) || h.requests[0].body["provider"] != nil || h.requests[0].body["tools"] != nil {
		t.Fatalf("body: %v", h.requests[0].body)
	}
	mustContain(t, logs.String(), "usage_source=final_chunk_empty_choices", "key=reasoning_content", "dialect=matches_dialect")
	mustNotContain(t, logs.String(), `msg="host-routed model"`)
}

// A custom OpenAI-format host: nothing declared. Plain OpenAI shape, either reasoning key read, assumptions logged.
func TestOllamaCloudShapedStreamAllUnknown(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`data: {"model":"gpt-oss:120b","choices":[{"index":0,"delta":{"role":"assistant","reasoning":"hmm"}}]}`,
			`data: {"model":"gpt-oss:120b","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`,
			`data: {"model":"gpt-oss:120b","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`,
			"data: [DONE]")
	})
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Custom host", "gpt-oss:120b", compatdialect.Dialect{}, true)
	out, sink, err := dispatch(a, true, 50)
	if err != nil || out.Usage == nil {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if sink.text(seam.StreamReasoningDelta) != "hmm" {
		t.Fatalf("reasoning not read: %+v", sink.events)
	}
	body := h.requests[0].body
	if body["max_tokens"] != float64(50) || body["tools"] == nil || body["provider"] != nil {
		t.Fatalf("assumed shape: %v", body)
	}
	if so, _ := body["stream_options"].(map[string]any); so["include_usage"] != true {
		t.Fatalf("stream_options assumed: %v", body)
	}
	mustContain(t, logs.String(), "dialect.token_limit_param=unknown:assumed", "fields.assumed.token_limit_param=", "key=reasoning", "dialect=assumed")
}

// A host that sends usage unprompted gets no stream_options; a non-streaming
// reply carries usage and the served model in the body.
func TestNonStreamingAndStreamUsageAlways(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"served-x","choices":[{"message":{"content":"plain","reasoning_content":"why"},"finish_reason":"length"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	})
	d := compatdialect.Dialect{StreamUsage: compatdialect.Declare(compatdialect.UsageAlways)}
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Custom", "policy/cheap", d, false)
	out, sink, err := dispatch(a, false, 0)
	if err != nil || out.StopReason != seam.StopReasonMaxTokens || sink.text(seam.StreamContentDelta) != "plain" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if h.requests[0].body["stream_options"] != nil || h.requests[0].body["stream"] != false {
		t.Fatalf("body: %v", h.requests[0].body)
	}
	mustContain(t, logs.String(), "fields.host_routed=true", "fields.model=policy/cheap", "served_model=served-x", "usage_source=response_body")
}
