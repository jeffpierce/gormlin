package message

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const summaryChunkPrefix = "NEXT HISTORICAL SOURCE CHUNK (canonical data):\n"

// runSummaryChunks runs summarizeContextSource over source in view with a
// window that holds only a few hundred tokens of source per request, and
// returns each request's source-chunk text.
func runSummaryChunks(t *testing.T, view, source string) []string {
	t.Helper()
	var mu sync.Mutex
	var chunks []string
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		mu.Lock()
		chunks = append(chunks, strings.TrimPrefix(req.Command.Input.Blocks[1].Text, summaryChunkPrefix))
		mu.Unlock()
		_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "REQUESTS: continue"}}}})
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
	}}
	a := samplingAuthority(&samplingUsage{})
	job := samplingTurnJob(adapter)
	base := *job.policyOuterRequest
	const out = int64(512)
	fixed := contextplan.Estimate(contextSummaryRequest(base, view, "REQUESTS: continue", "", out))
	budget := contextSummaryBudget{ProviderWindow: out + fixed + 400, Scale: 1}
	plan := contextplan.Plan{Source: source, SourceView: view}
	if _, _, _, err := a.summarizeContextSource(context.Background(), job, adapter, base, plan, nil, budget, out, 0, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	return chunks
}

func TestAttributedRunKeepsEveryChunkOfALargeBlockAttributed(t *testing.T) {
	source := `{"prior_summary":"","removed_source_data":[{"assistant_data":[],"at":"2026-12-02T12:00:00Z","input_author":"operator","kind":"committed_entry","user_data":[{"author":"operator","text":"` +
		strings.Repeat("request ", 2000) + `","type":"text"}]}],"summarized_turns":[]}`
	chunks := runSummaryChunks(t, contextplan.SourceViewAttributed, source)
	fragments := 0
	for i, chunk := range chunks {
		if !strings.Contains(chunk, "request ") {
			continue
		}
		fragments++
		for _, want := range []string{`"at":"2026-12-02T12:00:00Z"`, `"input_author":"operator"`, `"author":"operator"`} {
			if !strings.Contains(chunk, want) {
				t.Fatalf("v2 chunk %d of %d carries text without %s", i+1, len(chunks), want)
			}
		}
	}
	if fragments < 2 {
		t.Fatalf("the block fit one request (%d chunks with text); the test proves nothing", fragments)
	}
}

func TestLegacyRunKeepsThePlainByteChunks(t *testing.T) {
	source := strings.Repeat("source ", 2000)
	chunks := runSummaryChunks(t, contextplan.SourceViewCanonical, source)
	if len(chunks) < 2 {
		t.Fatalf("legacy source fit one request: %d chunks", len(chunks))
	}
	if joined := strings.Join(chunks, ""); joined != source {
		t.Fatalf("legacy chunks are not the source's own consecutive bytes (%d vs %d bytes)", len(joined), len(source))
	}
	for i, chunk := range chunks {
		if strings.Contains(chunk, "ATTRIBUTION") {
			t.Fatalf("legacy chunk %d got attribution headers", i+1)
		}
	}
}

func TestSummaryCarryReceiptNamesTheInstructionSent(t *testing.T) {
	var logs bytes.Buffer
	a := samplingAuthority(&samplingUsage{})
	a.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	job := samplingTurnJob(nil)
	previous := "REQUESTS:\n- \"fix the compaction prompt\" (2026-12-02T18:35:00Z)\n"
	req := contextSummaryRequest(*job.policyOuterRequest, contextplan.SourceViewAttributed, "", "", 512)
	req.ContextPreparationInstructions = compactSummaryFormat.instruction
	a.noteSummaryCarry(job, contextplan.SourceViewAttributed, req.ContextPreparationInstructions, 2, previous, "REQUESTS: none")
	if out := logs.String(); !strings.Contains(out, "compaction brief dropped items") || !strings.Contains(out, "instruction_version=brief-v1-compact") {
		t.Fatalf("carry receipt did not name the compact instruction:\n%s", out)
	}
	logs.Reset()
	req.ContextPreparationInstructions = "some other prompt"
	a.noteSummaryCarry(job, contextplan.SourceViewAttributed, req.ContextPreparationInstructions, 2, previous, "REQUESTS: none")
	if out := logs.String(); !strings.Contains(out, "carry not checked") || strings.Contains(out, "brief-v1") {
		t.Fatalf("unknown instruction was not reported as unchecked:\n%s", out)
	}
}
