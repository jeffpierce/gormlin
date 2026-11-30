package openaicompat

import (
	"errors"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRateLimitIsTypedWithRetryAfterAndHeaders(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.Header().Set("X-RateLimit-Limit-Requests", "20")
		w.Header().Set("X-RateLimit-Remaining-Requests", "0")
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":{"code":429,"message":"slow down","metadata":{"raw":"secret prompt text"}}}`))
	})
	a, logs := newAdapter(t, h, compatdialect.KindOpenRouter, "OpenRouter", "m", compatdialect.Dialect{}, false)
	out, sink, err := dispatch(a, true, 10)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeRateLimited || typed.UnderlyingCause.RetryAfterMS == nil || *typed.UnderlyingCause.RetryAfterMS != 7000 {
		t.Fatalf("err=%v out=%+v", err, out.Failure)
	}
	if out.Failure == nil || out.Failure.Retryability != seam.RetrySafeAfterBackoff || out.Evidence[0].RetryAfterMS == nil || *out.Evidence[0].RetryAfterMS != 7000 {
		t.Fatalf("failure/evidence: %+v %+v", out.Failure, out.Evidence)
	}
	if last := sink.events[len(sink.events)-1]; last.EventType != seam.StreamMessageFailed {
		t.Fatalf("terminal: %+v", last)
	}
	mustContain(t, logs.String(), "retry_after_ms=7000", "x-ratelimit-limit-requests=20", "x-ratelimit-remaining-requests=0")
	mustNotContain(t, logs.String(), "secret prompt text", "sk-test-secret")
}

func TestPaymentRequiredIsCreditFailure(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(402)
		_, _ = w.Write([]byte(`{"error":{"code":402,"message":"Insufficient credits"}}`))
	})
	a, _ := newAdapter(t, h, compatdialect.KindOpenRouter, "OpenRouter", "m", compatdialect.Dialect{}, false)
	out, _, err := dispatch(a, false, 10)
	if err == nil || out.Failure == nil {
		t.Fatalf("expected failure, err=%v", err)
	}
	f := out.Failure
	if f.Code != seam.CodeProviderRejected || f.Retryability != seam.RetryNever || f.Presentation != seam.PresentationOperatorAttention ||
		f.UnderlyingCause.Type != "insufficient_credits" {
		t.Fatalf("failure: %+v", f)
	}
	mustContain(t, f.Message, "OpenRouter")
}

func TestAuthAndParameterRejections(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   seam.Code
		reason string
	}{
		{401, `{"error":{"code":401,"message":"bad key"}}`, seam.CodeAuthRejected, ""},
		{403, `{"error":{"message":"nope"}}`, seam.CodeAuthRejected, ""},
		{400, `{"error":{"type":"invalid_request_error","code":"unsupported_parameter","param":"max_tokens","message":"x"}}`, seam.CodeProviderRejected, "rejected_parameter:max_tokens"},
	}
	for _, c := range cases {
		h := newHost(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(c.status); _, _ = w.Write([]byte(c.body)) })
		a, _ := newAdapter(t, h, compatdialect.KindFireworks, "Fireworks", "m", compatdialect.Dialect{}, false)
		out, _, err := dispatch(a, false, 10)
		if err == nil || out.Failure == nil || out.Failure.Code != c.code || out.Failure.UnderlyingCause.Reason != c.reason {
			t.Fatalf("status %d: err=%v failure=%+v", c.status, err, out.Failure)
		}
	}
}

func TestMidStreamErrorUnder200IsTypedFailure(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `data: {"choices":[{"delta":{"content":"partial"}}]}`,
			`data: {"id":"gen","error":{"code":"server_error","message":"upstream died"},"choices":[{"delta":{"content":""},"finish_reason":"error"}]}`)
	})
	a, logs := newAdapter(t, h, compatdialect.KindOpenRouter, "OpenRouter", "m", compatdialect.Dialect{}, false)
	out, sink, err := dispatch(a, true, 10)
	if err == nil || out.Failure == nil || out.TerminalEventType != seam.StreamMessageFailed || out.Failure.UnderlyingCause.Type != "server_error" {
		t.Fatalf("err=%v out=%+v", err, out)
	}
	if sink.text(seam.StreamContentDelta) != "partial" {
		t.Fatal("partial text should have streamed before the error")
	}
	mustContain(t, logs.String(), "msg=unit.end", "outcome=failed", "fields.host_error.code=server_error", "cause.code=")
}

func TestOnly200ErrorBodyIsTypedFailure(t *testing.T) {
	for _, stream := range []bool{true, false} {
		h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"error":{"code":402,"message":"credits"}}`))
		})
		a, _ := newAdapter(t, h, compatdialect.KindOpenRouter, "OpenRouter", "m", compatdialect.Dialect{}, false)
		out, _, err := dispatch(a, stream, 10)
		if err == nil || out.Failure == nil || out.Failure.UnderlyingCause.Type != "insufficient_credits" {
			t.Fatalf("stream=%v err=%v failure=%+v", stream, err, out.Failure)
		}
	}
}

func TestToolsRefusedBeforeAnyRequestWhenUnsupported(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) { t.Error("request must not be sent") })
	d := compatdialect.Dialect{ToolCalling: compatdialect.Declare(compatdialect.Unsupported)}
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Tiny Host", "m", d, true)
	out, sink, err := dispatch(a, true, 10)
	var refusal *provider.RequestRefusal
	if !errors.As(err, &refusal) || refusal.Reason != "tool_calling_unsupported_by_host" {
		t.Fatalf("err=%v", err)
	}
	if h.count() != 0 || (out.Started != nil && *out.Started) || len(sink.events) != 0 {
		t.Fatalf("requests=%d started=%v events=%d", h.count(), out.Started, len(sink.events))
	}
	mustContain(t, logs.String(), "outcome=refused", "effect_state=none", "cause.detail=")

	// The same dialect without tools in the request sends normally.
	h2 := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `data: {"choices":[{"delta":{"content":"fine"},"finish_reason":"stop"}]}`, "data: [DONE]")
	})
	a2, _ := newAdapter(t, h2, compatdialect.KindCustom, "Tiny Host", "m", d, false)
	if _, _, err := dispatch(a2, true, 10); err != nil || h2.count() != 1 {
		t.Fatalf("err=%v count=%d", err, h2.count())
	}
}

func TestToolCallDeltaRepairs(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`data: {"choices":[{"delta":{"tool_calls":[{"function":{"name":"lookup","arguments":"{\"a\":"}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"1}"}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"id":"call_second","function":{"name":"lookup","arguments":""}}]},"finish_reason":"tool_calls"}]}`,
			"data: [DONE]")
	})
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, true)
	out, _, err := dispatch(a, true, 10)
	if err != nil || len(out.ToolCalls) != 2 {
		t.Fatalf("err=%v out=%+v", err, out)
	}
	first, second := out.ToolCalls[0], out.ToolCalls[1]
	if first.ID == "" || first.IDSource == seam.ToolCallIDProvider || string(first.Arguments) != `{"a":1}` {
		t.Fatalf("first call not repaired: %+v", first)
	}
	if second.ID != "call_second" || string(second.Arguments) != "{}" || first.ID == second.ID {
		t.Fatalf("second call: %+v", second)
	}
	mustContain(t, logs.String(), "counts.repair.tool_call_missing_index=", "counts.repair.tool_call_missing_id=", "counts.repair.tool_call_empty_arguments=")
}

func TestHostRoutedDetection(t *testing.T) {
	for model, want := range map[string]bool{"openrouter/auto": true, "foo/auto": true, "auto": true, "policy/x": true,
		"dynamic/route": true, "org/model:fastest": true, "org/model:cheapest": true, "openai/gpt-5": false, "autoformer": false} {
		if isHostRouted(model) != want {
			t.Errorf("%s: want %v", model, want)
		}
	}
}
