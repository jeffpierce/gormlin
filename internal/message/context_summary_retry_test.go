package message

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCompactFallbackWindowAndLegacy(t *testing.T) {
	for _, tc := range []struct {
		name, view string
		window     int64
		capped     bool
		wantCalls  int
		wantErr    error
	}{
		{"small route", contextplan.SourceViewAttributed, 4096, false, 1, nil},
		{"too small", contextplan.SourceViewAttributed, 64, false, 0, errContextSummaryRetryNoSpace},
		{"legacy", contextplan.SourceViewCanonical, 4096, false, 0, errContextSummaryRetryNoSpace},
		{"compact capped", contextplan.SourceViewAttributed, 4096, true, 1, errContextSummaryRetryNoSpace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent seam.DispatchRequest
			adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
				sent = req
				if tc.capped {
					return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
				}
				_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "REQUESTS: continue"}}}})
				return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
			}}
			a := samplingAuthority(&samplingUsage{})
			job := samplingTurnJob(adapter)
			text, used, _, _, _, err := a.compactSummaryFallback(context.Background(), job, adapter, *job.policyOuterRequest, tc.view, "", strings.Repeat("source ", 1000), 0, &contextSummaryBudget{ProviderWindow: tc.window, Scale: 1}, 2048, 12, 0, nil, 0, nil, 1, errContextSummaryRetryNoSpace)
			if !errors.Is(err, tc.wantErr) || adapter.callCount() != tc.wantCalls {
				t.Fatalf("error=%v calls=%d", err, adapter.callCount())
			}
			if tc.wantErr == nil && (text != "REQUESTS: continue" || used <= 0 || sent.ContextPreparationInstructions != contextbrief.CompactSummaryInstruction || sent.MaxTokens != 1024) {
				t.Fatalf("text=%q used=%d reserve=%d", text, used, sent.MaxTokens)
			}
		})
	}
}

func TestCappedSummaryFallsBackOn4096Window(t *testing.T) {
	var requests []seam.DispatchRequest
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		requests = append(requests, req)
		if len(requests) == 1 {
			return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
		}
		_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "REQUESTS: continue"}}}})
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
	}}
	a := samplingAuthority(&samplingUsage{})
	job := samplingTurnJob(adapter)
	base := *job.policyOuterRequest
	source := strings.Repeat("source ", 1000)
	budget := contextSummaryBudget{ProviderWindow: 4096, Scale: 1}
	first, used, estimate, err := nextContextSummaryChunkWithin(base, contextplan.SourceViewAttributed, "", source, budget.inputLimit(2048), 2048)
	if err != nil {
		t.Fatal(err)
	}
	text, _, _, _, _, err := a.summarizeContextChunkWithRetry(context.Background(), job, adapter, base, first, contextplan.SourceViewAttributed, "", source, 0, &budget, 2048, used, estimate, false, nil, nil, 1)
	if err != nil || text != "REQUESTS: continue" || len(requests) != 2 || requests[1].ContextPreparationInstructions != contextbrief.CompactSummaryInstruction {
		t.Fatalf("text=%q err=%v attempts=%d", text, err, len(requests))
	}
}

const retryAttributionMarker = "ATTRIBUTION (source fragment): "

func retryTestSource() string {
	return `{"prior_summary":"","removed_source_data":[{"assistant_data":[],"at":"2026-12-02T12:00:00Z","input_author":"operator","kind":"committed_entry","user_data":[{"author":"operator","text":"` +
		strings.Repeat("request ", 6000) + `","type":"text"}]}],"summarized_turns":[]}`
}

// cappedThenOK answers the first request with an output cap and records every request.
func cappedThenOK(requests *[]seam.DispatchRequest) *fakeAdapter {
	return &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		*requests = append(*requests, req)
		if len(*requests) == 1 {
			return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
		}
		_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "REQUESTS: continue"}}}})
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
	}}
}

func retryChunkText(req seam.DispatchRequest) string { return req.Command.Input.Blocks[1].Text }

func runCappedRetry(t *testing.T, view, source string, window int64) (requests []seam.DispatchRequest, used int, retryErr error) {
	t.Helper()
	adapter := cappedThenOK(&requests)
	a := samplingAuthority(&samplingUsage{})
	job := samplingTurnJob(adapter)
	base := *job.policyOuterRequest
	budget := contextSummaryBudget{ProviderWindow: window, Scale: 1}
	first, firstUsed, estimate, err := nextContextSummaryChunkWithin(base, view, "", source, budget.inputLimit(2048), 2048)
	if err != nil {
		t.Fatal(err)
	}
	_, used, _, _, _, retryErr = a.summarizeContextChunkWithRetry(context.Background(), job, adapter, base, first, view, "", source, 0, &budget, 2048, firstUsed, estimate, false, nil, nil, 1)
	return requests, used, retryErr
}

func TestAttributedRetryChunkCutsInsideBlockWithAttribution(t *testing.T) {
	source := retryTestSource()
	requests, used, err := runCappedRetry(t, contextplan.SourceViewAttributed, source, 16384)
	if err != nil || len(requests) != 2 {
		t.Fatalf("err=%v requests=%d", err, len(requests))
	}
	retry := requests[1]
	if !retry.ContextSummaryRetry || retry.ContextPreparationInstructions == contextbrief.CompactSummaryInstruction {
		t.Fatalf("second request is not the normal retry: retry=%v", retry.ContextSummaryRetry)
	}
	chunk := retryChunkText(retry)
	if used <= 0 || used >= len(source) || !strings.Contains(chunk, "request request") || !strings.Contains(chunk, retryAttributionMarker) {
		t.Fatalf("retry chunk not an attributed fragment: used=%d of %d attribution=%v", used, len(source), strings.Contains(chunk, retryAttributionMarker))
	}
	for _, want := range []string{`"at":"2026-12-02T12:00:00Z"`, `"input_author":"operator"`, `"author":"operator"`} {
		if !strings.Contains(chunk, want) {
			t.Fatalf("retry fragment missing %s", want)
		}
	}
}

func TestLegacyRetryChunkIsUnattributedAndUnchanged(t *testing.T) {
	source := retryTestSource()
	requests, used, err := runCappedRetry(t, contextplan.SourceViewCanonical, source, 16384)
	if err != nil || len(requests) != 2 {
		t.Fatalf("err=%v requests=%d", err, len(requests))
	}
	budget := contextSummaryBudget{ProviderWindow: 16384, Scale: 1}
	want, wantUsed, _, err := nextContextSummaryChunkWithin(requests[1], contextplan.SourceViewCanonical, "", source, budget.inputLimit(4096), 4096)
	if err != nil || used != wantUsed || retryChunkText(requests[1]) != retryChunkText(want) || strings.Contains(retryChunkText(requests[1]), "ATTRIBUTION") {
		t.Fatalf("legacy retry changed: used=%d want=%d err=%v", used, wantUsed, err)
	}
	if !strings.HasSuffix(retryChunkText(requests[1]), source[:used]) {
		t.Fatal("legacy retry chunk is not the plain source prefix")
	}
}

func TestAttributedCompactFallbackKeepsAttributionAndFits(t *testing.T) {
	var sent seam.DispatchRequest
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		sent = req
		_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "REQUESTS: continue"}}}})
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
	}}
	a := samplingAuthority(&samplingUsage{})
	job := samplingTurnJob(adapter)
	source, budget := retryTestSource(), contextSummaryBudget{ProviderWindow: 16384, Scale: 1}
	_, used, estimate, _, _, err := a.compactSummaryFallback(context.Background(), job, adapter, *job.policyOuterRequest, contextplan.SourceViewAttributed, "", source, 0, &budget, 2048, 12, 0, nil, 0, nil, 1, errContextSummaryRetryNoSpace)
	chunk := retryChunkText(sent)
	if err != nil || used <= 0 || used >= len(source) || sent.ContextPreparationInstructions != contextbrief.CompactSummaryInstruction ||
		!strings.Contains(chunk, retryAttributionMarker) || !strings.Contains(chunk, `"input_author":"operator"`) {
		t.Fatalf("err=%v used=%d of %d compact=%v chunk attributed=%v", err, used, len(source), sent.ContextPreparationInstructions == contextbrief.CompactSummaryInstruction, strings.Contains(chunk, retryAttributionMarker))
	}
	if limit := budget.inputLimit(1024); estimate > limit || estimate != contextplan.Estimate(sent) {
		t.Fatalf("estimate %d exceeds limit %d or differs from request estimate %d", estimate, limit, contextplan.Estimate(sent))
	}
}

func TestAttributedRetryOnSuffixFallsBackToPlainChunk(t *testing.T) {
	source := retryTestSource()
	suffix := source[len(source)/2:]
	requests, used, err := runCappedRetry(t, contextplan.SourceViewAttributed, suffix, 16384)
	if err != nil || len(requests) != 2 || used <= 0 || strings.Contains(retryChunkText(requests[1]), retryAttributionMarker) {
		t.Fatalf("suffix retry: err=%v requests=%d used=%d", err, len(requests), used)
	}
}

// compactResumeRequest builds the compact request a resume re-sends for a parked compact retry.
func compactResumeRequest(t *testing.T, a *Authority, job *dispatchJob, source string, budget contextSummaryBudget) (seam.DispatchRequest, seam.DispatchRequest, int, int64) {
	t.Helper()
	base := *job.policyOuterRequest
	base.ContextSummaryRetry = true
	req, used, estimate, err := a.retryChunk(job, 1, base, contextplan.SourceViewAttributed, "", source, 0, budget.inputLimit(1024), 1024, contextbrief.CompactSummaryInstruction)
	if err != nil {
		t.Fatal(err)
	}
	return base, req, used, estimate
}

func TestCappedCompactRequestSettlesRetryExhaustedWithoutSecondCall(t *testing.T) {
	for _, tc := range []struct {
		name    string
		resumed bool
	}{{"first compact request", false}, {"resumed compact retry", true}} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []seam.DispatchRequest
			adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
				requests = append(requests, req)
				return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
			}}
			a := samplingAuthority(&samplingUsage{})
			job := samplingTurnJob(adapter)
			source, budget := retryTestSource(), contextSummaryBudget{ProviderWindow: 16384, Scale: 1}
			base, req, used, estimate := compactResumeRequest(t, a, job, source, budget)
			retained := 0
			retain := func(seam.DispatchRequest, int, []seam.OpaqueID) error { retained++; return nil }
			text, _, _, _, sent, err := a.summarizeContextChunkWithRetry(context.Background(), job, adapter, base, req, contextplan.SourceViewAttributed, "", source, 0, &budget, 2048, used, estimate, tc.resumed, nil, retain, 1)
			if !errors.Is(err, errContextSummaryRetryExhausted) || text != "" || sent != "" || len(requests) != 1 || retained != 0 {
				t.Fatalf("text=%q sent=%q err=%v calls=%d retained=%d", text, sent, err, len(requests), retained)
			}
			if contextSummaryFailureReason(err) != "output_cap_exhausted" {
				t.Fatalf("cause=%q", contextSummaryFailureReason(err))
			}
		})
	}
}

func TestCappedFullRequestStillFallsBackWhenRetryAlreadyUsed(t *testing.T) {
	var requests []seam.DispatchRequest
	adapter := cappedThenOK(&requests)
	a := samplingAuthority(&samplingUsage{})
	job := samplingTurnJob(adapter)
	source, budget := retryTestSource(), contextSummaryBudget{ProviderWindow: 16384, Scale: 1}
	base := *job.policyOuterRequest
	base.ContextSummaryRetry = true
	first, used, estimate, err := nextAttributedSummaryChunk(base, "", source, 0, budget.inputLimit(4096), 4096)
	if err != nil {
		t.Fatal(err)
	}
	text, _, _, _, sent, err := a.summarizeContextChunkWithRetry(context.Background(), job, adapter, base, first, contextplan.SourceViewAttributed, "", source, 0, &budget, 2048, used, estimate, true, nil, nil, 1)
	if err != nil || text != "REQUESTS: continue" || len(requests) != 2 || sent != contextbrief.CompactSummaryInstruction ||
		requests[0].ContextPreparationInstructions == contextbrief.CompactSummaryInstruction {
		t.Fatalf("text=%q err=%v calls=%d sent=%q", text, err, len(requests), sent)
	}
}
