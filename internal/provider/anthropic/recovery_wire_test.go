package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type betaCredential struct{ discoveryCredential }

func (betaCredential) Apply(r *http.Request) error {
	r.Header.Set("Authorization", "Bearer test")
	r.Header.Set("anthropic-beta", "oauth-2025-04-20")
	return nil
}

// boundBody is the vendor's first-attempt message in its full envelope: with
// the beta-header sentence, a trailing sentence naming the first changed
// message and the request id it is over 512 bytes, so a classifier that only
// parses a 512-byte prefix misses it (model-migration.md, preserved thinking).
const boundBody = `{"type":"error","error":{"type":"invalid_request_error","message":"messages.13.content.0: Invalid ` +
	"`signature` in `thinking` block. The block is bound to a different conversation. Remove the block, or set " +
	"`thinking.block_binding.prefix_mismatch_behavior` to \\\"drop_block\\\". That setting requires the " +
	"`thinking-binding-controls-2026-08-01` value in the `anthropic-beta` header. Content that preceded this block " +
	"when it was created is missing from this request, starting at `messages.12`." +
	`"},"request_id":"req_011CZ4bound0000000000000000"}`

func okSSE(stopReason string) string {
	return strings.Join([]string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg-1","usage":{}}}`,
		`event: content_block_start` + "\n" + `data: {"index":0,"content_block":{"type":"text","text":"x"}}`,
		`event: content_block_stop` + "\n" + `data: {"index":0}`,
		`event: message_delta` + "\n" + `data: {"delta":{"stop_reason":"` + stopReason + `","stop_details":{"type":"refusal","category":"cyber"}}}`,
		`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
	}, "\n\n") + "\n\n"
}

// Preserved thinking (vendor rule): a 400 naming a thinking block bound to a
// different conversation is replayed once with drop_block under the controls
// beta (merged with the credential's own beta), and, when that beta is
// refused, once more with every thinking block stripped. Text stays. A
// max_tokens lowering earlier in the same dispatch has its own replay budget,
// and the receipt names both adjustments.
func TestThinkingBindingRejectionReplaysWithVendorRecoveries(t *testing.T) {
	if len(boundBody) <= errorBodyPrefixLimit {
		t.Fatalf("fixture must exceed the %d-byte evidence prefix, got %d", errorBodyPrefixLimit, len(boundBody))
	}
	type seen struct {
		beta string
		body map[string]json.RawMessage
	}
	var requests []seen
	replies := []struct {
		status int
		body   string
	}{
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: 2048 > 1024, which is the maximum allowed number of output tokens for claude-recovery-chain"}}`},
		{400, boundBody},
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"Unexpected value(s) ` + "`thinking-binding-controls-2026-08-01`" + ` for the ` + "`anthropic-beta`" + ` header."}}`},
		{200, okSSE("end_turn")},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&body)
		requests = append(requests, seen{r.Header.Get("anthropic-beta"), body})
		reply := replies[len(requests)-1]
		w.WriteHeader(reply.status)
		_, _ = w.Write([]byte(reply.body))
	}))
	defer server.Close()
	encoded := `{"model":"claude-recovery-chain","max_tokens":2048,"stream":true,"thinking":{"type":"adaptive"},"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"q"}]},` +
		`{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"s"},{"type":"text","text":"a"}]},` +
		`{"role":"user","content":[{"type":"text","text":"next"}]}]}`
	adapter := NewAdapterAtBase("b", server.Client(), server.URL, preflightCodec(func(seam.DispatchRequest) ([]byte, error) {
		return []byte(encoded), nil
	}), NewSSECodec(nil), nil)
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Credential: betaCredential{},
		Binding: seam.BindingCoordinate{AccountID: "account-recovery-test", VendorModelID: "claude-recovery-chain"}}, &thinkingSink{})
	if err != nil || out.TerminalEventType != seam.StreamMessageCompleted || len(requests) != 4 {
		t.Fatalf("recovery did not complete: requests=%d terminal=%q err=%v", len(requests), out.TerminalEventType, err)
	}
	if string(requests[1].body["max_tokens"]) != "1024" {
		t.Fatalf("max_tokens replay sent %s", requests[1].body["max_tokens"])
	}
	if requests[2].beta != "oauth-2025-04-20,"+thinkingBindingBeta ||
		!strings.Contains(string(requests[2].body["thinking"]), `"block_binding":{"prefix_mismatch_behavior":"drop_block"}`) {
		t.Fatalf("drop_block replay shape: beta=%q thinking=%s", requests[2].beta, requests[2].body["thinking"])
	}
	stripped := string(requests[3].body["messages"])
	if requests[3].beta != "oauth-2025-04-20" || strings.Contains(stripped, "thinking") || !strings.Contains(stripped, `"text":"a"`) ||
		string(requests[3].body["max_tokens"]) != "1024" {
		t.Fatalf("strip replay shape: beta=%q max_tokens=%s messages=%s", requests[3].beta, requests[3].body["max_tokens"], stripped)
	}
	want := []seam.RequestAdjustment{
		{Setting: "max_tokens", Decision: "lowered", Reason: "output_limit_stated_by_anthropic", Requested: "2048", Sent: "1024"},
		{Setting: "reasoning_replay", Decision: "dropped", Reason: "thinking_stripped_after_rejection", Count: 1},
	}
	if len(out.RequestAdjustments) != len(want) || out.RequestAdjustments[0] != want[0] || out.RequestAdjustments[1] != want[1] {
		t.Fatalf("receipt adjustments = %+v, want %+v", out.RequestAdjustments, want)
	}
}

// A safety-classifier refusal arrives as HTTP 200 with stop_reason "refusal";
// it must end as a named failure, never as a completed answer.
func TestRefusalStopIsANamedFailureNotACompletion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(okSSE("refusal")))
	}))
	defer server.Close()
	adapter := NewAdapterAtBase("b", server.Client(), server.URL, preflightCodec(func(seam.DispatchRequest) ([]byte, error) {
		return []byte(`{"model":"claude-opus-5-5","max_tokens":1024,"stream":true,"messages":[]}`), nil
	}), NewSSECodec(nil), nil)
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Credential: betaCredential{},
		Binding: seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"}}, &thinkingSink{})
	if err == nil || out.TerminalEventType != seam.StreamMessageFailed || out.Failure == nil ||
		out.Failure.UnderlyingCause.Reason != "safety_refusal" || !strings.Contains(out.Failure.Message, "Category: Cyber (cyber)") {
		t.Fatalf("refusal was not a named failure: terminal=%q failure=%+v err=%v", out.TerminalEventType, out.Failure, err)
	}
}
