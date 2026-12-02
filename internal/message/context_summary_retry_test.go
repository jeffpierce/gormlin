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
			text, used, _, _, err := a.compactSummaryFallback(context.Background(), job, adapter, *job.policyOuterRequest, tc.view, "", strings.Repeat("source ", 1000), contextSummaryBudget{ProviderWindow: tc.window, Scale: 1}, 2048, 12, 0, nil, 0, nil, 1, errContextSummaryRetryNoSpace)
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
	text, _, _, _, err := a.summarizeContextChunkWithRetry(context.Background(), job, adapter, base, first, contextplan.SourceViewAttributed, "", source, budget, 2048, used, estimate, false, nil, nil, 1)
	if err != nil || text != "REQUESTS: continue" || len(requests) != 2 || requests[1].ContextPreparationInstructions != contextbrief.CompactSummaryInstruction {
		t.Fatalf("text=%q err=%v attempts=%d", text, err, len(requests))
	}
}
