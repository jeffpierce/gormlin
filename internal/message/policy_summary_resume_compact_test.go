package message

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A resumed summary whose later chunk the full prompt cannot frame does what a
// fresh run does (summarizeUnframedChunk): it tries the compact prompt under the
// saved budget. These tests resume the join conversation parked one chunk before
// its end, so exactly one chunk is left after the parked request, and make the
// parked request's answer decide whether that last chunk frames.

// lastButOnePark runs the join conversation at the window where a long rolling
// summary leaves room for the compact prompt only, and returns the run and the
// index of its second-to-last request: a full-prompt chunk whose resume leaves one
// chunk after it.
func lastButOnePark(t *testing.T) (*joinRun, int) {
	t.Helper()
	r := runPark(t, chunkTwoFramingWindow(t), neverCapped, chunkTwoBrief)
	i := len(r.requests) - 2
	if r.err != nil || i < 2 || isCompactRequest(r.requests[i]) || r.parks[i].SourceOffset == 0 {
		t.Fatalf("test setup: %d requests, second-to-last compact=%v, err %v", len(r.requests), i >= 0 && isCompactRequest(r.requests[i]), r.err)
	}
	return r, i
}

// resumeAnswers is the resumed run's provider: the parked request is answered
// with first, every later one with a short brief (or an output cap, for a compact
// request, when capCompact). It records each request on the fixture and the cursor
// the resumed run had retained as that request went out.
func resumeAnswers(first string, capCompact bool, retained *[]policySummaryCursor) func(f *resumeFixture) *fakeAdapter {
	return func(f *resumeFixture) *fakeAdapter {
		return &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
			f.requests = append(f.requests, req)
			*retained = append(*retained, *f.job.policySummary)
			if capCompact && isCompactRequest(req) {
				return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
			}
			reply := "REQUESTS: continue"
			if len(f.requests) == 1 {
				reply = first
			}
			_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: reply}}}})
			return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
		}}
	}
}

// The next chunk fits only the compact prompt: one compact request goes out at
// the saved offset, retained as that chunk's first attempt, the receipts name
// brief-v1-compact, and the summary completes.
func TestResumedLaterChunkThatFitsOnlyTheCompactPromptSendsTheCompactRequest(t *testing.T) {
	r, i := lastButOnePark(t)
	var retained []policySummaryCursor
	f, store, err := resumeParked(t, r, i, resumeAnswers(chunkTwoPrevious, false, &retained))
	if err != nil || len(f.requests) != 2 {
		t.Fatalf("resume sent %d requests, want the parked one and one compact one; err %v\n%s", len(f.requests), err,
			strings.Join(joinLogLines(f.logs.String(), "message: resumed summary chunk could not be fitted"), "\n"))
	}
	compact := f.requests[1]
	if !f.cursor.pendingRequestMatches(f.requests[0]) || !isCompactRequest(compact) || compact.ContextSummaryRetry {
		t.Fatalf("requests: parked sent as is %v, second is compact %v, marked a retry %v",
			f.cursor.pendingRequestMatches(f.requests[0]), isCompactRequest(compact), compact.ContextSummaryRetry)
	}
	chunk := f.cursor.ChunkIndex + 2 // the chunk after the parked one, 1-based
	park := retained[1]
	if park.RetryPending || park.PendingInstructionVersion != contextbrief.CompactVersion || !park.pendingRequestMatches(compact) ||
		park.ChunkIndex != f.cursor.ChunkIndex+1 || park.SourceOffset != f.cursor.SourceOffset+f.cursor.PendingSourceBytes {
		t.Fatalf("cursor retained for the compact request: %+v", park)
	}
	if store.saved == nil || len(store.saved.SummaryUsageAttemptIDs) != len(f.cursor.CompletedAttemptIDs)+2 {
		t.Fatalf("resume did not save a checkpoint counting both requests: %+v", store.saved)
	}
	logs := f.logs.String()
	one := func(msg string, want ...string) string {
		t.Helper()
		lines := joinLogLines(logs, msg)
		if len(lines) != 1 {
			t.Fatalf("%q lines = %d:\n%s", msg, len(lines), logs)
		}
		for _, w := range want {
			if !strings.Contains(lines[0], w) {
				t.Fatalf("%q lacks %q: %s", msg, w, lines[0])
			}
		}
		return lines[0]
	}
	at := "chunk=" + strconv.Itoa(chunk) + " "
	one("message: compaction brief full instruction cannot frame chunk", "decision=compact_fallback", "cause=framing", at, "source_offset="+strconv.Itoa(park.SourceOffset))
	one("compaction brief compact fallback", at, "after_output_cap=false", "instruction_version=brief-v1-compact")
	one("message: context summary retry completed", at, "instruction_version=brief-v1-compact")
	one("message: resumed conversation context compaction completed", "instruction_version=brief-v1-compact")
	if lines := joinLogLines(logs, "message: resumed summary chunk could not be fitted"); len(lines) != 0 {
		t.Fatalf("a chunk the compact prompt frames was settled as unfittable: %v", lines)
	}
}

// Neither prompt can frame the chunk: it settles typed with both causes and
// the ERROR line carries them, and no provider call is made for that chunk.
func TestResumedLaterChunkNeitherPromptCanFrameSettlesTypedWithBothCauses(t *testing.T) {
	r, i := lastButOnePark(t)
	var retained []policySummaryCursor
	huge := "REQUESTS: " + strings.Repeat("a long rolling summary line. ", 3000)
	f, _, err := resumeParked(t, r, i, resumeAnswers(huge, false, &retained))
	if len(f.requests) != 1 || !f.cursor.pendingRequestMatches(f.requests[0]) {
		t.Fatalf("want exactly the parked request and no call for the chunk nothing frames, got %d: %v", len(f.requests), err)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeContextSummaryFailed || typed.UnderlyingCause.Reason != "window_too_small" {
		t.Fatalf("want typed context_summary_failed (window_too_small): %v", err)
	}
	const either = "compact instruction does not fit the window either ("
	message := typed.UnderlyingCause.Message
	full, compact, found := strings.Cut(message, either)
	if !found || !strings.Contains(full, "full instruction cannot frame it ("+errContextSummaryFraming.Error()) ||
		(!strings.Contains(compact, errContextSummaryFraming.Error()) && !strings.Contains(compact, errContextSummaryNoSpace.Error())) {
		t.Fatalf("typed cause does not carry both the full and the compact prompt's own causes: %q", message)
	}
	if restoreLoopWaits(f.job, err) || !heldSummarySettles(err) {
		t.Fatal("a chunk neither prompt can frame must settle, not wait")
	}
	lines := joinLogLines(f.logs.String(), "message: resumed summary chunk could not be fitted")
	if len(lines) != 1 || !strings.Contains(lines[0], "level=ERROR") || !strings.Contains(lines[0], "decision=fail_resume") ||
		!strings.Contains(lines[0], "compact_cause=") || !strings.Contains(lines[0], "cause=") ||
		!strings.Contains(lines[0], "chunk="+strconv.Itoa(f.cursor.ChunkIndex+2)+" ") {
		t.Fatalf("ERROR line does not carry both causes: %v", lines)
	}
	// The typed cause carries exactly the two causes the ERROR line logged.
	for _, key := range []string{" cause=", " compact_cause="} {
		_, rest, _ := strings.Cut(lines[0], key+"\"")
		logged, _, _ := strings.Cut(rest, "\"")
		if logged == "" || !strings.Contains(message, logged) {
			t.Fatalf("typed cause lacks the logged %s%q: %q", key, logged, message)
		}
	}
	t.Logf("typed cause: %s", message)
	t.Logf("%s", lines[0])
	if got := joinLogLines(f.logs.String(), "message: compaction brief compact request cannot be framed"); len(got) != 1 || !strings.Contains(got[0], "decision=fail_compact_fallback") {
		t.Fatalf("compact framing receipt: %v", got)
	}
}

// A compact first attempt that caps on a resumed later chunk gets its one
// larger-reserve retry; that retry caps too, so the chunk settles as the framing
// failure that says the compact request was sent. Two compact calls, never a third.
func TestResumedLaterChunkCompactRequestThatCapsGetsOneLargerReserveRetryThenSettles(t *testing.T) {
	r, i := lastButOnePark(t)
	var retained []policySummaryCursor
	f, _, err := resumeParked(t, r, i, resumeAnswers(chunkTwoPrevious, true, &retained))
	compacts := 0
	for _, req := range f.requests {
		if isCompactRequest(req) {
			compacts++
		}
	}
	var failure *contextSummaryFramingFailure
	if compacts != 2 || len(f.requests) != 3 || !errors.As(err, &failure) || !failure.CompactRequestSent || !errors.Is(err, errContextSummaryFraming) {
		t.Fatalf("capped compact request on a resumed later chunk: %d compact of %d calls, err %v", compacts, len(f.requests), err)
	}
	checkLargerReserveRetry(t, f.requests[1], f.requests[2], retained[1], retained[2])
	if !heldSummarySettles(err) || restoreLoopWaits(f.job, err) {
		t.Fatalf("a capped compact request must settle, not wait: %v", err)
	}
}
