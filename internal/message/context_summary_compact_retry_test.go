package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A compact request that was its chunk's FIRST attempt (the full prompt could
// not frame the chunk) and capped gets one retry. Every summary request already
// goes out with thinking off or at the lowest effort (each adapter decides that
// from Purpose), so ContextSummaryRetry alone changes no request byte: the
// retry differs by a larger output reserve over a smaller span re-cut from the
// same offset. A retry that caps is exhausted (two calls); a larger reserve
// that cannot frame sends nothing more (one call).

func firstAttemptCompactCaps(_ int, req seam.DispatchRequest) bool {
	return isCompactRequest(req) && !req.ContextSummaryRetry
}

func everyCompactCaps(_ int, req seam.DispatchRequest) bool { return isCompactRequest(req) }

// requestBytes is what a provider codec is given, minus ContextSummaryRetry:
// every adapter reads that flag for its receipts only.
func requestBytes(t *testing.T, req seam.DispatchRequest) []byte {
	t.Helper()
	req.ContextSummaryRetry = false
	raw, err := json.Marshal(struct {
		Request     policyRequestState
		Instruction string
	}{capturePolicyRequest(req), req.ContextPreparationInstructions})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// checkLargerReserveRetry asserts that retry is first's one retry: compact both,
// only the retry flagged, a larger reserve over no larger a span at the same
// offset (the same span only when the rest of the source still fits), never the
// same request bytes, and a cursor that names the retry and counts the first
// attempt as completed.
func checkLargerReserveRetry(t *testing.T, first, retry seam.DispatchRequest, firstPark, retryPark policySummaryCursor) {
	t.Helper()
	same := bytes.Equal(requestBytes(t, first), requestBytes(t, retry))
	t.Logf("first: compact=%v ContextSummaryRetry=%v reserve=%d offset=%d span=%d completed=%d",
		isCompactRequest(first), first.ContextSummaryRetry, first.MaxTokens, firstPark.SourceOffset, firstPark.PendingSourceBytes, len(firstPark.CompletedAttemptIDs))
	t.Logf("retry: compact=%v ContextSummaryRetry=%v reserve=%d offset=%d span=%d completed=%d RetryPending=%v version=%q identical_request_bytes=%v",
		isCompactRequest(retry), retry.ContextSummaryRetry, retry.MaxTokens, retryPark.SourceOffset, retryPark.PendingSourceBytes,
		len(retryPark.CompletedAttemptIDs), retryPark.RetryPending, retryPark.PendingInstructionVersion, same)
	if !isCompactRequest(first) || !isCompactRequest(retry) || first.ContextSummaryRetry || !retry.ContextSummaryRetry {
		t.Fatal("want a compact first attempt, then a compact retry")
	}
	if same || retry.MaxTokens <= first.MaxTokens || retryPark.SourceOffset != firstPark.SourceOffset ||
		retryPark.PendingSourceBytes > firstPark.PendingSourceBytes {
		t.Fatalf("the retry is not a larger-reserve re-cut (identical request bytes %v)", same)
	}
	if !retryPark.RetryPending || retryPark.PendingInstructionVersion != contextbrief.CompactVersion || !retryPark.pendingRequestMatches(retry) ||
		retryPark.PendingOutputTokens != retry.MaxTokens || len(retryPark.CompletedAttemptIDs) != len(firstPark.CompletedAttemptIDs)+1 {
		t.Fatalf("cursor retained for the retry: %+v", retryPark)
	}
}

// cappingResume resumes the park at index over a provider that answers the
// first capped(n) requests with an output cap, and records each request and the
// cursor retained as it went out.
func cappingResume(t *testing.T, r *joinRun, index int, capped func(n int) bool) (*resumeFixture, *parkSaveStore, []seam.DispatchRequest, []policySummaryCursor, error) {
	t.Helper()
	var sent []seam.DispatchRequest
	var parks []policySummaryCursor
	f, store, err := resumeParked(t, r, index, func(f *resumeFixture) *fakeAdapter {
		return &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
			sent = append(sent, req)
			parks = append(parks, *f.job.policySummary)
			if capped(len(sent)) {
				return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
			}
			_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: steadyBrief(0)}}}})
			return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
		}}
	})
	return f, store, sent, parks, err
}

// The first attempt caps, the larger-reserve retry answers, and the summary
// completes. A park between the two resumes by sending the retained retry once.
func TestFramingCompactFirstAttemptThatCapsGetsOneLargerReserveRetry(t *testing.T) {
	r := runPark(t, chunkOneFramingWindow(t), firstAttemptCompactCaps, steadyBrief)
	if r.err != nil || len(r.requests) < 2 {
		t.Fatalf("%d requests, err %v\n%s", len(r.requests), r.err, r.logs)
	}
	checkFramingPark(t, r, 0)
	checkLargerReserveRetry(t, r.requests[0], r.requests[1], r.parks[0], r.parks[1])
	caps := joinLogLines(r.logs, "message: context summary output capped")
	if len(caps) == 0 || !strings.Contains(caps[0], "decision=retry") || !strings.Contains(caps[0], "instruction_version=brief-v1-compact") ||
		!strings.Contains(caps[0], "retry_output_reserve_tokens="+strconv.FormatInt(r.requests[1].MaxTokens, 10)) {
		t.Fatalf("retry receipt: %v", caps)
	}
	t.Logf("%s", caps[0])
	f, store, err := resumeParked(t, r, 1, nil)
	checkResumeSendsParkedOnce(t, f, store, err, r, 1)
}

// Resumed from the first attempt's park: the parked request caps, the retry is
// sent once with the larger reserve, and the checkpoint counts both calls.
func TestResumedCompactFirstAttemptThatCapsSendsTheLargerReserveRetry(t *testing.T) {
	r := runPark(t, chunkOneFramingWindow(t), neverCapped, steadyBrief)
	f, store, sent, parks, err := cappingResume(t, r, 0, func(n int) bool { return n == 1 })
	if err != nil || len(sent) < 2 || !f.cursor.pendingRequestMatches(sent[0]) || store.saved == nil ||
		len(store.saved.SummaryUsageAttemptIDs) != len(f.cursor.CompletedAttemptIDs)+len(sent) {
		t.Fatalf("resume: %d calls, err %v, saved %+v", len(sent), err, store.saved)
	}
	checkLargerReserveRetry(t, sent[0], sent[1], parks[0], parks[1])
}

// The retry that caps is exhausted: two calls for the chunk, never a third.
// Fresh, it settles as the framing failure that says the compact request was
// sent; resumed from the first attempt's park it is the same two calls; resumed
// from the retry's park, already a retry, it is that one call.
func TestFramingCompactRequestThatCapsGetsOneRetryThenIsExhaustedAfterTwoCalls(t *testing.T) {
	r := runPark(t, chunkOneFramingWindow(t), everyCompactCaps, steadyBrief)
	var failure *contextSummaryFramingFailure
	if len(r.requests) != 2 || !errors.As(r.err, &failure) || !failure.CompactRequestSent {
		t.Fatalf("capped framing-path compact requests: %d calls, err %v", len(r.requests), r.err)
	}
	checkFramingPark(t, r, 0)
	checkLargerReserveRetry(t, r.requests[0], r.requests[1], r.parks[0], r.parks[1])
	caps := joinLogLines(r.logs, "message: context summary output capped")
	if len(caps) != 2 || !strings.Contains(caps[0], "decision=retry") || !strings.Contains(caps[1], "decision=fail") ||
		!strings.Contains(caps[1], "cause=output_cap_exhausted") || !strings.Contains(caps[1], "attempt=2") {
		t.Fatalf("cap receipts: %v", caps)
	}
	for _, tc := range []struct {
		name         string
		index, calls int
	}{{"resumed first attempt", 0, 2}, {"resumed retry", 1, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, sent, parks, err := cappingResume(t, r, tc.index, func(int) bool { return true })
			if len(sent) != tc.calls || !f.cursor.pendingRequestMatches(sent[0]) || !errors.Is(err, errContextSummaryRetryExhausted) || restoreLoopWaits(f.job, err) {
				t.Fatalf("%d calls, err %v", len(sent), err)
			}
			if tc.calls == 2 {
				checkLargerReserveRetry(t, sent[0], sent[1], parks[0], parks[1])
			}
			if caps := joinLogLines(f.logs.String(), "message: context summary output capped"); len(caps) != tc.calls ||
				!strings.Contains(caps[len(caps)-1], "decision=fail") {
				t.Fatalf("cap receipts: %v", caps)
			}
		})
	}
}

// tightCompactWindow frames the compact request at its halved reserve, never
// the full instruction, and not the compact one at the larger retry reserve.
func tightCompactWindow(t *testing.T) func(seam.DispatchRequest) int64 {
	return func(base seam.DispatchRequest) int64 {
		w := compactAt(base, "") + framingTestOut/2 + 600
		larger, err := largerContextSummaryOutputReserve(w, framingTestOut/2)
		if err != nil || compactAt(base, "") <= w-larger || fullAt(base, "") <= w-framingTestOut {
			t.Fatal("test setup: only the compact request at its halved reserve may frame")
		}
		return w
	}
}

// A larger reserve that cannot frame sends no retry: exhausted after one call,
// fresh and resumed.
func TestCompactFirstAttemptWhoseLargerReserveCannotFrameIsOneCall(t *testing.T) {
	r := runPark(t, tightCompactWindow(t), everyCompactCaps, steadyBrief)
	var failure *contextSummaryFramingFailure
	if len(r.requests) != 1 || !isCompactRequest(r.requests[0]) || !errors.As(r.err, &failure) || !failure.CompactRequestSent {
		t.Fatalf("%d calls, err %v", len(r.requests), r.err)
	}
	caps := joinLogLines(r.logs, "message: context summary output capped")
	if len(caps) != 1 || !strings.Contains(caps[0], "decision=fail") || !strings.Contains(caps[0], "cause=retry_window_too_small") ||
		!strings.Contains(caps[0], "retry_framing_error=") {
		t.Fatalf("cap receipt: %v", caps)
	}
	t.Logf("%s", caps[0])
	f, _, sent, _, err := cappingResume(t, r, 0, func(int) bool { return true })
	if len(sent) != 1 || !f.cursor.pendingRequestMatches(sent[0]) || !errors.Is(err, errContextSummaryRetryExhausted) {
		t.Fatalf("resumed: %d calls, err %v", len(sent), err)
	}
}
