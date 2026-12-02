package message

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// runPark runs the join conversation through summarizeContextSource at a
// window the test sizes from the real request estimates (framingTestOut is the
// output reserve). Every request records the cursor retained for it, as the
// provider call began, the way runJoin does.
func runPark(t *testing.T, window func(base seam.DispatchRequest) int64, capped func(n int, req seam.DispatchRequest) bool, brief func(n int) string) *joinRun {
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
	w := window(r.project)
	budget := contextSummaryBudget{Window: w, ProviderWindow: w, PreparationWindow: w, KeepTail: 1, FinalFitLimit: w, Scale: 1}
	r.summary, r.sent, _, r.err = a.summarizeContextSource(context.Background(), r.job, adapter, r.project, r.plan, nil, budget, framingTestOut, 0, nil, nil, false)
	r.logs = logs.String()
	return r
}

func isCompactRequest(req seam.DispatchRequest) bool {
	return req.ContextPreparationInstructions == contextbrief.CompactSummaryInstruction
}

// chunkOneFramingWindow leaves the full instruction no room for one source
// byte (the framing path) while the compact request, whose reserve is half,
// still fits.
func chunkOneFramingWindow(t *testing.T) func(seam.DispatchRequest) int64 {
	return func(base seam.DispatchRequest) int64 {
		w := framingTestOut + fullAt(base, "") - 8
		if compactAt(base, "") > w-framingTestOut/2 {
			t.Fatal("test setup: compact cannot frame chunk 1")
		}
		return w
	}
}

// chunkTwoPrevious is a long first brief, so chunk 2's previous summary alone
// pushes the full instruction out of the window while chunk 1 still fits.
var chunkTwoPrevious = "REQUESTS: " + strings.Repeat("kept item ", 120)

func chunkTwoFramingWindow(t *testing.T) func(seam.DispatchRequest) int64 {
	return func(base seam.DispatchRequest) int64 {
		w := framingTestOut + fullAt(base, chunkTwoPrevious) - 8
		if compactAt(base, chunkTwoPrevious) > w-framingTestOut/2 || fullAt(base, "") > w-framingTestOut {
			t.Fatal("test setup: chunk 1 must fit the full instruction and chunk 2 only the compact one")
		}
		return w
	}
}

func chunkTwoBrief(n int) string {
	if n == 1 {
		return chunkTwoPrevious
	}
	return "REQUESTS: continue"
}

func neverCapped(int, seam.DispatchRequest) bool { return false }

// parkedFramingCompact returns the run and the index of the first compact
// request, failing unless it is the want-th chunk's first request.
func parkedFramingCompact(t *testing.T, r *joinRun, chunk int) int {
	t.Helper()
	for i, req := range r.requests {
		if !isCompactRequest(req) {
			continue
		}
		if p := r.parks[i]; p.ChunkIndex != chunk-1 || len(p.CompletedAttemptIDs) != chunk-1 {
			t.Fatalf("first compact request is chunk %d with %d completed attempts, want chunk %d", p.ChunkIndex+1, len(p.CompletedAttemptIDs), chunk)
		}
		return i
	}
	t.Fatalf("no compact request among %d (err %v)\n%s", len(r.requests), r.err, r.logs)
	return -1
}

// checkFramingPark asserts what a compact request sent because the full prompt
// could not be framed must retain: nothing was sent for this chunk, so it is
// the chunk's FIRST attempt, not a retry.
func checkFramingPark(t *testing.T, r *joinRun, i int) {
	t.Helper()
	req, park := r.requests[i], r.parks[i]
	if req.ContextSummaryRetry || park.RetryPending {
		t.Errorf("framing-fallback compact request is marked a retry: request retry=%v cursor RetryPending=%v completed=%d chunk=%d",
			req.ContextSummaryRetry, park.RetryPending, len(park.CompletedAttemptIDs), park.ChunkIndex)
	}
	if !isCompactRequest(req) || !park.pendingRequestMatches(req) {
		t.Errorf("retained cursor does not name the compact request sent")
	}
}

// parkSaveStore accepts the resumed checkpoint the shared store double refuses.
type parkSaveStore struct {
	keyframeContextStore
	saved *seam.ContextCheckpoint
}

func (s *parkSaveStore) SaveContextCheckpoint(_ context.Context, _ seam.ContextCheckpointTarget, c seam.ContextCheckpoint) error {
	s.saved = &c
	return nil
}

// resumeParked resumes the park at index after admission (grant cleared), over
// the adapter the caller supplies or the fixture's own, and returns the
// fixture, its store and resume's error.
func resumeParked(t *testing.T, r *joinRun, index int, adapter func(f *resumeFixture) *fakeAdapter) (*resumeFixture, *parkSaveStore, error) {
	t.Helper()
	f := newResumeFixture(t, r, index, "REQUESTS: resumed")
	store := &parkSaveStore{}
	f.a.store, f.job.policyResume = store, nil
	f.cursor.EstimatedTokensBefore = 1 << 30 // the harness parked with before=0; a real park knows the request it shrinks
	if adapter != nil {
		f.job.provider.adapter = adapter(f)
	}
	return f, store, f.resume()
}

// checkResumeSendsParkedOnce asserts the resumed turn sent the retained compact
// request first and exactly once, as parked, counted its attempt, and went on:
// to a saved checkpoint, or (a small window) to the next chunk's typed framing
// failure, whose receipt counts the parked request's attempt as completed.
func checkResumeSendsParkedOnce(t *testing.T, f *resumeFixture, store *parkSaveStore, err error, r *joinRun, index int) {
	t.Helper()
	if len(f.requests) == 0 {
		t.Fatalf("resume made no provider call: %v", err)
	}
	same := 0
	for _, req := range f.requests {
		if f.cursor.pendingRequestMatches(req) {
			same++
		}
	}
	if sent := f.requests[0]; same != 1 || !f.cursor.pendingRequestMatches(sent) || !isCompactRequest(sent) || sent.ContextSummaryRetry != r.requests[index].ContextSummaryRetry {
		t.Errorf("the parked request was not sent first and once: %d identical of %d calls, compact=%v retry=%v want retry=%v",
			same, len(f.requests), isCompactRequest(sent), sent.ContextSummaryRetry, r.requests[index].ContextSummaryRetry)
	}
	if err == nil {
		if store.saved == nil || len(store.saved.SummaryUsageAttemptIDs) != len(f.cursor.CompletedAttemptIDs)+len(f.requests) {
			t.Errorf("resume finished without a checkpoint counting its %d attempts: %+v", len(f.requests), store.saved)
		}
		return
	}
	var typed seam.TypedError
	lines := joinLogLines(f.logs.String(), "message: resumed summary chunk could not be fitted")
	want := "completed_attempts=" + strconv.Itoa(len(f.cursor.CompletedAttemptIDs)+len(f.requests))
	if !errors.As(err, &typed) || typed.UnderlyingCause.Reason != "window_too_small" || len(lines) != 1 || !strings.Contains(lines[0], want) {
		t.Errorf("resume did not go on past the parked request (want %s): %v / %v", want, err, lines)
	}
}

// A compact fallback parked before its first send (the full prompt could not
// be framed) is the chunk's first attempt: it resumes, sending that request
// once.
func TestFramingCompactParkedOnChunkOneResumesAsTheFirstAttempt(t *testing.T) {
	r := runPark(t, chunkOneFramingWindow(t), neverCapped, steadyBrief)
	i := parkedFramingCompact(t, r, 1)
	checkFramingPark(t, r, i)
	f, store, err := resumeParked(t, r, i, nil)
	checkResumeSendsParkedOnce(t, f, store, err, r, i)
}

func TestFramingCompactParkedOnALaterChunkResumesAsTheFirstAttempt(t *testing.T) {
	r := runPark(t, chunkTwoFramingWindow(t), neverCapped, chunkTwoBrief)
	i := parkedFramingCompact(t, r, 2)
	if r.parks[i].SourceOffset == 0 {
		t.Fatal("chunk 2 parked at source offset 0")
	}
	checkFramingPark(t, r, i)
	f, store, err := resumeParked(t, r, i, nil)
	checkResumeSendsParkedOnce(t, f, store, err, r, i)
}

// The compact request that follows a SENT and capped request is still a retry:
// the cursor says so, and it resumes as before.
func TestAfterCapCompactParkStaysARetryAndResumesAsToday(t *testing.T) {
	r := runJoin(t, 4096, func(n int, req seam.DispatchRequest) bool { return n > 1 && !isCompactRequest(req) }, steadyBrief)
	i := -1
	for n, req := range r.requests {
		if isCompactRequest(req) && r.parks[n].SourceOffset > 0 {
			i = n
			break
		}
	}
	if i < 0 {
		t.Fatalf("no compact fallback after the first chunk (%d requests, err %v)", len(r.requests), r.err)
	}
	req, park := r.requests[i], r.parks[i]
	if !req.ContextSummaryRetry || !park.RetryPending || len(park.CompletedAttemptIDs) <= park.ChunkIndex {
		t.Fatalf("after-cap compact park: request retry=%v RetryPending=%v completed=%d chunk=%d", req.ContextSummaryRetry, park.RetryPending, len(park.CompletedAttemptIDs), park.ChunkIndex)
	}
	f, store, err := resumeParked(t, r, i, nil)
	checkResumeSendsParkedOnce(t, f, store, err, r, i)
}

// A compact request that caps is the last fallback and settles exhausted with
// that one call. The rule keys on the instruction, not on the retry flag, so it
// holds for the framing-path compact request too, on the run that sent it
// (a typed framing failure that says the compact request was sent) and when it
// is resumed after a park (retry exhausted).
func TestFramingCompactRequestThatCapsIsOneCallThenExhausted(t *testing.T) {
	capsCompact := func(_ int, req seam.DispatchRequest) bool { return isCompactRequest(req) }
	r := runPark(t, chunkOneFramingWindow(t), capsCompact, steadyBrief)
	var failure *contextSummaryFramingFailure
	if len(r.requests) != 1 || !errors.As(r.err, &failure) || !failure.CompactRequestSent {
		t.Fatalf("capped framing-path compact request: %d calls, err %v", len(r.requests), r.err)
	}
	checkFramingPark(t, r, 0)
	var calls int
	f, _, err := resumeParked(t, r, 0, func(*resumeFixture) *fakeAdapter {
		return &fakeAdapter{behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
			calls++
			return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
		}}
	})
	if calls != 1 || !errors.Is(err, errContextSummaryRetryExhausted) || len(f.requests) != 0 {
		t.Fatalf("resumed capped framing-path compact request: %d calls, err %v", calls, err)
	}
	if lines := joinLogLines(f.logs.String(), "message: context summary output capped"); len(lines) != 1 || !strings.Contains(lines[0], "decision=fail") {
		t.Fatalf("exhausted receipt: %v", lines)
	}
}

// The retained cursor of a compact request that was never a retry still names
// the compact instruction (the digest and rebuild need it) without RetryPending.
func TestRetainedCursorOfAFirstAttemptCompactRequestIsCompactNotARetry(t *testing.T) {
	c := retainedCursorFor(t, seam.DispatchRequest{ContextPreparationInstructions: contextbrief.CompactSummaryInstruction})
	if compact, known := c.pendingInstruction(); !compact || !known || c.RetryPending {
		t.Fatalf("first-attempt compact cursor: version %q RetryPending %v", c.PendingInstructionVersion, c.RetryPending)
	}
}

// With the "compact marker on a chunk that is not a retry" refusal gone, the
// rebuilt request's own checks must still refuse a park whose marker or retry
// flag was changed after it was retained: typed, no dispatch, no restore wait.
func TestTamperedMarkerOnANonRetryParkIsStillRefusedTyped(t *testing.T) {
	framing := runPark(t, chunkOneFramingWindow(t), neverCapped, steadyBrief)
	fi := parkedFramingCompact(t, framing, 1)
	full := runJoin(t, 8192, func(n int, _ seam.DispatchRequest) bool { return n == 2 }, steadyBrief)
	for _, tc := range []struct {
		name, want string
		run        *joinRun
		index      int
		tamper     func(*policySummaryCursor)
	}{
		{"compact marker stripped", "pending chunk refits to", framing, fi, func(c *policySummaryCursor) { c.PendingInstructionVersion = "" }},
		{"compact marker garbled", "unknown pending instruction version", framing, fi, func(c *policySummaryCursor) { c.PendingInstructionVersion = "brief-v9" }},
		{"first attempt claims to be a retry", "canonical pending request differs", framing, fi, func(c *policySummaryCursor) { c.RetryPending = true }},
		{"compact digest", "pending request digest differs", framing, fi, func(c *policySummaryCursor) { c.PendingRequestDigest = strings.Repeat("0", 64) }},
		{"compact marker added to a full first try", "pending request digest differs", full, 3, func(c *policySummaryCursor) { c.PendingInstructionVersion = contextbrief.CompactVersion }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t, tc.run, tc.index, "unused")
			if f.cursor.RetryPending {
				t.Fatal("test setup: the parked chunk is a retry")
			}
			tc.tamper(&f.cursor)
			err := f.resume()
			var typed seam.TypedError
			if !errors.As(err, &typed) || !isUnmatchedSummarySource(err) || typed.Code != seam.CodeContextSummaryFailed ||
				!strings.Contains(typed.UnderlyingCause.Message, tc.want) || restoreLoopWaits(f.job, err) || len(f.requests) != 0 {
				t.Fatalf("want a typed unmatched refusal naming %q, no wait, no dispatch: %v (waits %v, requests %d)", tc.want, err, restoreLoopWaits(f.job, err), len(f.requests))
			}
		})
	}
}
