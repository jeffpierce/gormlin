package message

import (
	"bytes"
	"context"
	"errors"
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

// framingRun is one summarizeContextSource run whose window the test sizes from
// the real request estimates; it records each request's instruction and the logs.
type framingRun struct {
	instructions []string
	logs         bytes.Buffer
	err          error
}

const framingTestOut = int64(512)

func framingSource() string {
	return `{"prior_summary":"","removed_source_data":[{"assistant_data":[],"at":"2026-12-02T12:00:00Z","input_author":"operator","kind":"committed_entry","user_data":[{"author":"operator","text":"` +
		strings.Repeat("request ", 2500) + `","type":"text"}]}],"summarized_turns":[]}`
}

// compactAt is the estimate of the compact request over one byte of source after previous.
func compactAt(base seam.DispatchRequest, previous string) int64 {
	req := contextSummaryRequest(base, contextplan.SourceViewAttributed, previous, "x", framingTestOut)
	req.ContextPreparationInstructions = compactSummaryFormat.instruction
	return contextplan.Estimate(req)
}

func fullAt(base seam.DispatchRequest, previous string) int64 {
	return contextplan.Estimate(contextSummaryRequest(base, contextplan.SourceViewAttributed, previous, "x", framingTestOut))
}

// runFraming runs the attributed source with firstReply as chunk 1's summary
// (every later chunk answers "REQUESTS: continue"); window receives the base
// request and returns the provider window.
func runFraming(t *testing.T, firstReply string, window func(base seam.DispatchRequest) int64) *framingRun {
	t.Helper()
	run := &framingRun{}
	var mu sync.Mutex
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		mu.Lock()
		run.instructions = append(run.instructions, req.ContextPreparationInstructions)
		reply := "REQUESTS: continue"
		if len(run.instructions) == 1 && firstReply != "" {
			reply = firstReply
		}
		mu.Unlock()
		_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: reply}}}})
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
	}}
	a := samplingAuthority(&samplingUsage{})
	a.log = slog.New(slog.NewTextHandler(&run.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	job := samplingTurnJob(adapter)
	base := *job.policyOuterRequest
	budget := contextSummaryBudget{ProviderWindow: window(base), Scale: 1}
	plan := contextplan.Plan{Source: framingSource(), SourceView: contextplan.SourceViewAttributed}
	_, _, _, run.err = a.summarizeContextSource(context.Background(), job, adapter, base, plan, nil, budget, framingTestOut, 0, nil, nil, false)
	return run
}

func (r *framingRun) line(t *testing.T, contains ...string) string {
	t.Helper()
	for _, line := range strings.Split(r.logs.String(), "\n") {
		ok := true
		for _, want := range contains {
			ok = ok && strings.Contains(line, want)
		}
		if ok {
			return line
		}
	}
	t.Fatalf("no log line contains %q:\n%s", contains, r.logs.String())
	return ""
}

func TestFullInstructionThatCannotFrameChunkOneFallsBackToCompact(t *testing.T) {
	run := runFraming(t, "", func(base seam.DispatchRequest) int64 {
		w := framingTestOut + fullAt(base, "") - 8 // full fits no source; compact's reserve is half, so it has room
		if compactAt(base, "") > w-framingTestOut/2 {
			t.Fatal("test setup: compact cannot fit either")
		}
		return w
	})
	if run.err != nil {
		t.Fatalf("compact fallback on chunk 1 failed: %v", run.err)
	}
	if len(run.instructions) == 0 || run.instructions[0] != compactSummaryFormat.instruction {
		t.Fatalf("chunk 1 was not sent under the compact instruction: %d requests", len(run.instructions))
	}
	run.line(t, "compaction brief full instruction cannot frame chunk", "cause=framing", "chunk=1 ", "source_offset=0")
	run.line(t, "compaction brief compact fallback", "chunk=1 ", "source_offset=0")
	run.line(t, "message: context summary chunk", "chunk=1 ", "instruction_version=brief-v1-compact", "outcome=ok")
}

func TestFullInstructionThatCannotFrameChunkTwoFallsBackToCompactOnlyThere(t *testing.T) {
	prev := "REQUESTS: " + strings.Repeat("kept item ", 120)
	run := runFraming(t, prev, func(base seam.DispatchRequest) int64 {
		w := framingTestOut + fullAt(base, prev) - 8 // chunk 1 (no previous summary) fits; chunk 2 (with prev) does not
		if compactAt(base, prev) > w-framingTestOut/2 {
			t.Fatal("test setup: compact cannot frame chunk 2")
		}
		return w
	})
	if run.err != nil {
		t.Fatalf("compact fallback on chunk 2 failed: %v", run.err)
	}
	if len(run.instructions) < 2 || run.instructions[0] == compactSummaryFormat.instruction || run.instructions[1] != compactSummaryFormat.instruction {
		t.Fatalf("want chunk 1 full and chunk 2 compact, got %d requests", len(run.instructions))
	}
	if len(run.instructions) > 2 && run.instructions[2] == compactSummaryFormat.instruction {
		t.Fatal("chunk 3 stayed on the compact instruction though the full one fits again")
	}
	run.line(t, "message: context summary chunk", "chunk=1 ", "instruction_version=brief-v1 ", "outcome=ok")
	offsetLine := run.line(t, "compaction brief compact fallback", "chunk=2 ")
	if strings.Contains(offsetLine, "source_offset=0 ") {
		t.Fatalf("chunk 2 fell back at source offset 0: %s", offsetLine)
	}
	run.line(t, "compaction brief full instruction cannot frame chunk", "cause=framing", "chunk=2 ")
	run.line(t, "message: context summary chunk", "chunk=2 ", "instruction_version=brief-v1-compact", "outcome=ok")
}

func TestChunkNeitherInstructionCanFrameFailsTypedWithoutAProviderCall(t *testing.T) {
	run := runFraming(t, "", func(base seam.DispatchRequest) int64 {
		w := framingTestOut/2 + compactAt(base, "") - 8
		if w <= framingTestOut {
			t.Fatal("test setup: window leaves the full instruction no input budget at all")
		}
		return w
	})
	var failure *contextSummaryFramingFailure
	if !errors.As(run.err, &failure) || !errors.Is(run.err, errContextSummaryFraming) {
		t.Fatalf("want a typed framing failure carrying errContextSummaryFraming, got %v", run.err)
	}
	if failure.Chunk != 1 || failure.SourceOffset != 0 || failure.CompactRequestSent {
		t.Fatalf("failure fields wrong: %+v", failure)
	}
	// Both causes: the full instruction's (Unwrap) and the compact request's own.
	if failure.CompactCause == nil || !strings.Contains(run.err.Error(), failure.CompactCause.Error()) || !strings.Contains(run.err.Error(), failure.Cause.Error()) {
		t.Fatalf("failure does not carry both causes: %v", run.err)
	}
	if len(run.instructions) != 0 {
		t.Fatalf("%d provider requests were sent for a chunk that cannot be framed", len(run.instructions))
	}
	run.line(t, "compaction brief compact request cannot be framed", "decision=fail_compact_fallback", "compact_framing_error=")
	run.line(t, "context summary failed", "source_offset=0", "compact_request_sent=false", "compact_framing_error=")
}

func TestLaterChunkNeitherInstructionCanFrameFailsTypedAfterTheFirstRequestOnly(t *testing.T) {
	prev := "REQUESTS: " + strings.Repeat("kept item ", 1500)
	run := runFraming(t, prev, func(base seam.DispatchRequest) int64 {
		w := framingTestOut/2 + compactAt(base, prev) - 8
		if w-framingTestOut <= fullAt(base, "") {
			t.Fatal("test setup: chunk 1 cannot be framed either")
		}
		return w
	})
	var failure *contextSummaryFramingFailure
	if !errors.As(run.err, &failure) || !errors.Is(run.err, errContextSummaryFraming) {
		t.Fatalf("want a typed framing failure, got %v", run.err)
	}
	if failure.Chunk != 2 || failure.SourceOffset == 0 || failure.CompactRequestSent {
		t.Fatalf("failure fields wrong: %+v", failure)
	}
	if len(run.instructions) != 1 {
		t.Fatalf("want exactly chunk 1's request, got %d", len(run.instructions))
	}
}
