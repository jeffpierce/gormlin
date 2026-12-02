package message

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// joinOuter is a conversation whose first operator request is one block far
// larger than a summary request at a 4,096-token window, so chunk boundaries
// land inside it.
func joinOuter() seam.DispatchRequest {
	outer := legacyParkFixtureRequest()
	big := strings.Repeat("Operator request 1: keep the brief honest, chunk by chunk. ", 300)
	outer.History.Entries[0].Input = seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: big}}}
	sampling := samplingTurnJob(nil).policyOuterRequest
	outer.Binding, outer.Credential = sampling.Binding, sampling.Credential
	return outer
}

type joinRun struct {
	requests []seam.DispatchRequest
	parks    []policySummaryCursor // the retained cursor as each request went out
	summary  string
	sent     string // the instruction summarizeContextSource reports for the final brief
	err      error
	logs     string
	plan     contextplan.Plan
	outer    seam.DispatchRequest
	project  seam.DispatchRequest
	job      *dispatchJob
}

// runJoin runs a whole v2 summary through the real chunker, retry chain and
// cursor capture. capped decides which requests the provider answers with an
// output cap; brief writes the answer to the n-th request.
func runJoin(t *testing.T, window int64, capped func(n int, req seam.DispatchRequest) bool, brief func(n int) string) *joinRun {
	t.Helper()
	r := &joinRun{outer: joinOuter()}
	var err error
	if r.project, err = contextplan.Project(r.outer, nil); err != nil {
		t.Fatal(err)
	}
	if r.plan, err = contextplan.Prepare(r.outer, nil, 1, contextplan.SourceViewAttributed); err != nil {
		t.Fatal(err)
	}
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		r.requests = append(r.requests, req)
		r.parks = append(r.parks, *r.job.policySummary)
		if capped(len(r.requests), req) {
			return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
		}
		_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: brief(len(r.requests))}}}})
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
	}}
	var logs bytes.Buffer
	a := samplingAuthority(&samplingUsage{})
	a.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r.job = samplingTurnJob(adapter)
	r.job.cmd = r.outer.Command
	out, err := contextSummaryOutputReserve(window)
	if err != nil {
		t.Fatal(err)
	}
	budget := contextSummaryBudget{Window: window, ProviderWindow: window, PreparationWindow: window, KeepTail: 1, FinalFitLimit: window, Scale: 1}
	r.summary, r.sent, _, r.err = a.summarizeContextSource(context.Background(), r.job, adapter, r.project, r.plan, nil, budget, out, 0, nil, nil, false)
	r.logs = logs.String()
	return r
}

func steadyBrief(int) string { return "REQUESTS:\n- \"keep the brief honest\" (2026-12-02T18:36:00Z)" }

func joinChunkText(req seam.DispatchRequest) string { return req.Command.Input.Blocks[1].Text }

// joinLogLines returns the log lines carrying msg.
func joinLogLines(logs, msg string) []string {
	var lines []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "msg=\""+msg+"\"") {
			lines = append(lines, line)
		}
	}
	return lines
}

// assertAttributed fails unless a chunk holding the big request's text names
// its row and block author and time.
func assertAttributed(t *testing.T, what string, req seam.DispatchRequest) {
	t.Helper()
	text := joinChunkText(req)
	if !strings.Contains(text, "keep the brief honest") {
		return
	}
	for _, want := range []string{`"at":"2026-12-02T18:36:00Z"`, `"input_author":"operator"`, `"author":"operator"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("%s carries the request's text without %s:\n%.400s", what, want, text)
		}
	}
}

// Witness 3 (normal run) and 5: at a 4,096-token window every chunk after the
// first is capped, falls back to the compact brief at its own offset, stays
// attributed, and every receipt after it names brief-v1-compact.
func TestJoinCompactFallbackOnLaterChunksIsAttributedAndNamedEverywhere(t *testing.T) {
	compact := func(req seam.DispatchRequest) bool {
		return req.ContextPreparationInstructions == contextbrief.CompactSummaryInstruction
	}
	r := runJoin(t, 4096, func(n int, req seam.DispatchRequest) bool { return n > 1 && !compact(req) }, steadyBrief)
	if r.err != nil {
		t.Fatalf("summary failed: %v\n%s", r.err, r.logs)
	}
	compacts := 0
	for i, req := range r.requests {
		assertAttributed(t, "request "+string(rune('0'+i%10)), req)
		if compact(req) && r.parks[i].SourceOffset > 0 {
			compacts++
			if !strings.Contains(joinChunkText(req), retryAttributionMarker) || r.parks[i].PendingInstructionVersion != contextbrief.CompactVersion {
				t.Fatalf("compact request %d at offset %d is not an attributed fragment or its park lost the version", i, r.parks[i].SourceOffset)
			}
		}
	}
	if compacts < 2 {
		t.Fatalf("only %d compact fallbacks after the first chunk (%d requests); the test proves nothing", compacts, len(r.requests))
	}
	if strings.Contains(r.logs, "attributed retry chunk unavailable") || len(joinLogLines(r.logs, "compaction brief compact fallback")) != compacts {
		t.Fatalf("plain retry WARN fired or compact fallback INFO missing:\n%s", r.logs)
	}
	sha := "instruction_sha256=" + contextbrief.Digest(contextbrief.CompactSummaryInstruction)
	for _, msg := range []string{"message: context summary retry completed", "message: compaction brief carried every item"} {
		lines := joinLogLines(r.logs, msg)
		if len(lines) < compacts {
			t.Fatalf("%d %q receipts for %d compact chunks", len(lines), msg, compacts)
		}
		for _, line := range lines {
			if !strings.Contains(line, "instruction_version=brief-v1-compact") || (strings.Contains(msg, "retry") && !strings.Contains(line, sha)) {
				t.Fatalf("receipt does not name the compact instruction: %s", line)
			}
		}
	}
	for _, line := range joinLogLines(r.logs, "message: context summary chunk") {
		if !strings.Contains(line, "chunk=1 ") && !strings.Contains(line, "instruction_version=brief-v1-compact") {
			t.Fatalf("chunk receipt does not name the compact instruction: %s", line)
		}
	}
	// context_compaction.go's ended receipt is checkBrief(summary, sentSummaryFormat(view, sent)).
	ended := checkBrief(r.summary, sentSummaryFormat(r.plan.SourceView, r.sent)).attrs()
	if ended[1] != contextbrief.CompactVersion || ended[3] != contextbrief.Digest(contextbrief.CompactSummaryInstruction) {
		t.Fatalf("ended receipt attrs = %v", ended[:4])
	}
	full := runJoin(t, 4096, func(int, seam.DispatchRequest) bool { return false }, steadyBrief)
	if full.err != nil || sentSummaryFormat(full.plan.SourceView, full.sent).version != contextbrief.Version || len(full.requests) < 3 {
		t.Fatalf("uncapped run: err=%v requests=%d sent=%q", full.err, len(full.requests), sentSummaryFormat(full.plan.SourceView, full.sent).version)
	}
	for i, req := range full.requests {
		assertAttributed(t, "uncapped request "+string(rune('0'+i%10)), req)
	}
}

// Witness 3 (retry): a capped later chunk retries smaller, still attributed.
func TestJoinRetryOfLaterChunkIsAttributed(t *testing.T) {
	r := runJoin(t, 8192, func(n int, _ seam.DispatchRequest) bool { return n == 2 }, steadyBrief)
	if r.err != nil || len(r.requests) < 3 {
		t.Fatalf("err=%v requests=%d\n%s", r.err, len(r.requests), r.logs)
	}
	retry, park := r.requests[2], r.parks[2]
	if !retry.ContextSummaryRetry || retry.ContextPreparationInstructions != contextSummaryInstruction || park.SourceOffset == 0 {
		t.Fatalf("third request is not chunk 2's normal retry: retry=%v offset=%d", retry.ContextSummaryRetry, park.SourceOffset)
	}
	if !strings.Contains(joinChunkText(retry), retryAttributionMarker) || strings.Contains(r.logs, "attributed retry chunk unavailable") {
		t.Fatalf("retry of chunk 2 lost its attribution:\n%.400s", joinChunkText(retry))
	}
	for i, req := range r.requests {
		assertAttributed(t, "retry-run request "+string(rune('0'+i%10)), req)
	}
}

// requalifyPark requalifies a park the way restart does and rebuilds its chunk
// the way resumePolicySummary does.
func (r *joinRun) requalifyPark(t *testing.T, cursor policySummaryCursor, sent seam.DispatchRequest) (seam.DispatchRequest, seam.DispatchRequest, error) {
	t.Helper()
	prepared, err := contextplan.Project(sent, nil)
	if err != nil {
		t.Fatal(err)
	}
	state := policyCheckpointState{Pending: capturePolicyRequest(prepared), Canonical: capturePolicyRequest(sent)}
	plan, pending, err := requalifyPolicySummarySource(cursor, state, r.outer, r.project, nil, cursor.KeepTailTokens, r.job)
	if err != nil {
		return seam.DispatchRequest{}, seam.DispatchRequest{}, err
	}
	budget, err := cursor.summaryBudget()
	if err != nil {
		t.Fatal(err)
	}
	compact, _ := cursor.pendingInstruction()
	base := r.project
	base.ContextSummaryRetry = cursor.RetryPending
	resumed, used, _, err := resumedSummaryChunk(base, plan, cursor, cursor.RollingSummary, cursor.SourceOffset, budget, cursor.pendingOutputTokens(), compact)
	if err == nil && used != cursor.PendingSourceBytes {
		t.Fatalf("resume rebuilt %d bytes, parked %d", used, cursor.PendingSourceBytes)
	}
	return pending, resumed, err
}

func roundTrip(t *testing.T, cursor policySummaryCursor) policySummaryCursor {
	t.Helper()
	raw, err := json.Marshal(cursor)
	if err != nil {
		t.Fatal(err)
	}
	var out policySummaryCursor
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Witness 3 (resume) and 5 (park mid-compact-retry): a later chunk parked while
// its compact retry or its normal retry was in flight requalifies and resumes
// with the same attributed request; qualify and resume agree on a marker
// stripped or garbled after the park (Prime item 3).
func TestJoinParkedRetriesResumeWithTheSameRequest(t *testing.T) {
	compact := runJoin(t, 4096, func(n int, req seam.DispatchRequest) bool {
		return n > 1 && req.ContextPreparationInstructions != contextbrief.CompactSummaryInstruction
	}, steadyBrief)
	normal := runJoin(t, 8192, func(n int, _ seam.DispatchRequest) bool { return n == 2 }, steadyBrief)
	for _, tc := range []struct {
		name  string
		run   *joinRun
		index int
	}{{"compact retry of chunk 2", compact, 2}, {"normal retry of chunk 2", normal, 2}, {"first try of chunk 3", normal, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			sent, cursor := tc.run.requests[tc.index], roundTrip(t, tc.run.parks[tc.index])
			if cursor.SourceOffset == 0 || !matchesSummaryPendingDigest(cursor, sent) {
				t.Fatalf("park at offset %d does not name the request sent", cursor.SourceOffset)
			}
			pending, resumed, err := tc.run.requalifyPark(t, cursor, sent)
			if err != nil {
				t.Fatalf("park did not requalify and resume: %v", err)
			}
			for what, req := range map[string]seam.DispatchRequest{"requalified": pending, "resumed": resumed} {
				if !policyJSONEqual(capturePolicyRequest(req), capturePolicyRequest(sent)) || req.ContextPreparationInstructions != sent.ContextPreparationInstructions {
					t.Fatalf("%s request differs from the one parked", what)
				}
			}
			assertAttributed(t, "resumed request", resumed)
		})
	}
	sent, cursor := compact.requests[2], roundTrip(t, compact.parks[2])
	stripped := cursor
	stripped.PendingInstructionVersion = ""
	if pending, resumed, err := compact.requalifyPark(t, stripped, sent); err == nil {
		if !policyJSONEqual(capturePolicyRequest(pending), capturePolicyRequest(resumed)) || pending.ContextPreparationInstructions != resumed.ContextPreparationInstructions {
			t.Fatal("qualify and resume disagree on a stripped compact marker")
		}
		t.Logf("stripped compact marker requalified as a full request over the same span")
	} else if !isUnmatchedSummarySource(err) {
		t.Fatalf("stripped compact marker failed untyped: %v", err)
	} else {
		t.Logf("stripped compact marker settles typed: %v", err)
	}
	garbled := cursor
	garbled.PendingInstructionVersion = "brief-v9"
	if _, _, err := compact.requalifyPark(t, garbled, sent); !isUnmatchedSummarySource(err) || !strings.Contains(err.Error(), "unknown pending instruction version") {
		t.Fatalf("unknown version did not settle typed unmatched: %v", err)
	}
}

// Witness 4: a ruling moved to FACTS, or kept but stripped of its time, in a
// later chunk's brief is WARNed as dropped by the real run.
func TestJoinRulingMovedOrStrippedIsWarnedDropped(t *testing.T) {
	first := "RULINGS:\n- \"never push the branch\" (2026-12-02T18:36:00Z)\nFACTS: none"
	for name, later := range map[string]string{
		"moved to FACTS":   "RULINGS: none\nFACTS:\n- \"never push the branch\" (2026-12-02T18:36:00Z)",
		"stripped of time": "RULINGS:\n- \"never push the branch\"\nFACTS: none",
	} {
		t.Run(name, func(t *testing.T) {
			r := runJoin(t, 4096, func(int, seam.DispatchRequest) bool { return false }, func(n int) string {
				if n == 1 {
					return first
				}
				return later
			})
			lines := joinLogLines(r.logs, "message: compaction brief dropped items")
			if r.err != nil || len(lines) == 0 || !strings.Contains(lines[0], "level=WARN") || !strings.Contains(lines[0], "chunk=2") {
				t.Fatalf("err=%v dropped-items WARN lines=%v", r.err, lines)
			}
		})
	}
}
