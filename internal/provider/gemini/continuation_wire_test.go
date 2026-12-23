package gemini

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects the provider-part continuation rule on this wire:
// after a switch, another provider's or another Gemini binding's opaque state
// is dropped (never refused, never echoed), this binding's own signature is
// replayed exactly, and every instruction source keeps its own system part.
func TestSwitchDropsForeignContinuationStateAndKeepsEveryInstruction(t *testing.T) {
	binding := testBinding()
	other := binding
	other.AccountID = "other-account"
	history := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockReasoning, Text: "openai", ProviderPart: &seam.ProviderPartState{Format: seam.OpenAIEncryptedReasoningV1, Signature: "openai-state"}},
		{Type: seam.ContentBlockReasoning, Text: "anthropic", ProviderPart: &seam.ProviderPartState{Format: seam.AnthropicThinkingSignatureV1, Signature: "anthropic-state"}},
		{Type: seam.ContentBlockText, Text: "", ProviderPart: &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: other, Signature: "other-binding"}},
		{Type: seam.ContentBlockText, Text: "visible answer", ProviderPart: &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: binding, Signature: "own-signature"}},
	}}
	req := seam.DispatchRequest{Binding: binding, Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary, Input: seam.TextContent("next")},
		History:         seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("first"), Response: &history}}},
		AgentDefinition: &seam.StandingAgentDefinition{Instructions: "agent persona"},
		SkillsIndex:     "host skills", GoalInstructions: "host goal context"}
	raw, plan, err := buildRequest(req, nil)
	if err != nil {
		t.Fatalf("foreign continuation state was refused: %v", err)
	}
	for _, foreign := range []string{"openai-state", "anthropic-state", "other-binding"} {
		if strings.Contains(string(raw), foreign) {
			t.Fatalf("foreign state %q reached the Gemini wire: %s", foreign, raw)
		}
	}
	var wire wireRequest
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	model := wire.Contents[1]
	if model.Role != "model" || len(model.Parts) != 1 || model.Parts[0].Text != "visible answer" || model.Parts[0].ThoughtSignature != "own-signature" {
		t.Fatalf("model turn = %#v, want only the visible answer with its own signature", model)
	}
	if wire.SystemInstruction == nil || len(wire.SystemInstruction.Parts) != 2 ||
		!strings.Contains(wire.SystemInstruction.Parts[0].Text, "agent persona") || wire.SystemInstruction.Parts[1].Text != "host skills" || strings.Contains(string(raw), "host goal context") {
		t.Fatalf("system instruction lost a source: %#v", wire.SystemInstruction)
	}
	if plan.projection.foreignSignatures != 3 || plan.projection.foreignReasoning != 2 || plan.projection.emptyCarriers != 1 {
		t.Fatalf("projection stats = %#v", plan.projection)
	}
}

// Protects the 429 pacing seam: Google's RetryInfo delay becomes the route's
// Retry-After evidence (read by the message pacer), and the quota window
// picks a rate-limit versus a daily quota hold.
func TestResourceExhaustedEnvelopePacesRouteAndNamesQuotaWindow(t *testing.T) {
	envelope := func(quota string) string {
		return `{"error":{"code":429,"message":"You exceeded your current quota.","status":"RESOURCE_EXHAUSTED","details":[` +
			`{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaMetric":"generativelanguage.googleapis.com/generate_content_free_tier_requests","quotaId":"` + quota + `"}]},` +
			`{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"37s"}]}}`
	}
	for _, tc := range []struct {
		quota string
		code  seam.Code
		cause string
	}{
		{"GenerateRequestsPerMinutePerProjectPerModel-FreeTier", seam.CodeRateLimited, "rate_limited"},
		{"GenerateRequestsPerDayPerProjectPerModel-FreeTier", seam.CodeProviderRejected, "daily_quota_exhausted"},
	} {
		body := envelope(tc.quota)
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		binding := testBinding()
		adapter, err := NewAdapter(binding, defaultBase, client, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Binding: binding, Credential: testCredential{}, StreamID: "stream",
			Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary}}, &testSink{})
		if err == nil || out.Failure == nil || out.Failure.Code != tc.code || out.Failure.UnderlyingCause.Type != tc.cause {
			t.Fatalf("%s: failure = %#v err=%v", tc.quota, out.Failure, err)
		}
		if out.Evidence[0].RetryAfterMS == nil || *out.Evidence[0].RetryAfterMS != 37000 || out.Evidence[0].ProviderStatus != "429" {
			t.Fatalf("%s: evidence = %#v, want Google's 37 s retry delay", tc.quota, out.Evidence[0])
		}
		if !strings.Contains(out.Failure.UnderlyingCause.Message, tc.quota) {
			t.Fatalf("%s: cause does not name the quota: %q", tc.quota, out.Failure.UnderlyingCause.Message)
		}
	}
}
