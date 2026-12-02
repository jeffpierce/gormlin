package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var resumeTestBudget = contextSummaryBudget{Window: 200000, ProviderWindow: 200000, PreparationWindow: 200000, FinalFitLimit: 100000, Scale: 1}

// parkedV2 parks a v2 summary mid-chunk-2 (rolling summary, nonzero offset)
// with the pending request the compact fallback would have retained.
func parkedV2(t *testing.T, compact bool) (contextplan.Plan, seam.DispatchRequest, seam.DispatchRequest, policySummaryCursor, int) {
	t.Helper()
	outer := legacyParkFixtureRequest()
	plan, err := contextplan.Prepare(outer, nil, 1)
	if err != nil || plan.SourceView != contextplan.SourceViewAttributed {
		t.Fatalf("plan: view %q err %v", plan.SourceView, err)
	}
	projected, err := contextplan.Project(outer, nil)
	if err != nil {
		t.Fatal(err)
	}
	const offset, size, out = 700, 900, int64(512)
	base := projected
	base.ContextSummaryRetry = true
	spans, err := attributedSourceSpans(plan.Source)
	if err != nil {
		t.Fatal(err)
	}
	pending := contextSummaryRequest(base, plan.SourceView, "rolling", attributedChunkText(plan.Source, offset, offset+size, spans), out)
	if compact {
		pending.ContextPreparationInstructions = contextbrief.CompactSummaryInstruction
	}
	job := &dispatchJob{}
	if err = retainPolicySummaryCursor(job, plan, nil, pending, plan.Source[offset:], "rolling", size, 1, resumeTestBudget, out, 0, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(job.policySummary)
	if err != nil {
		t.Fatal(err)
	}
	var cursor policySummaryCursor // what the store hands back after a park
	if err = json.Unmarshal(raw, &cursor); err != nil {
		t.Fatal(err)
	}
	return plan, projected, pending, cursor, offset
}

func resumeChunk(t *testing.T, plan contextplan.Plan, projected seam.DispatchRequest, cursor policySummaryCursor, offset int) (seam.DispatchRequest, int, error) {
	t.Helper()
	compact, known := cursor.pendingInstruction()
	if !known {
		t.Fatalf("instruction version %q unknown", cursor.PendingInstructionVersion)
	}
	base := projected
	base.ContextSummaryRetry = true
	req, used, _, err := resumedSummaryChunk(base, plan, cursor, "rolling", offset, resumeTestBudget, cursor.pendingOutputTokens(), compact)
	return req, used, err
}

// A v2 summary parked while its compact retry was pending resumes with the same
// pending request, and both receipts name brief-v1-compact.
func TestResumedV2SummaryRebuildsParkedCompactRetryExactly(t *testing.T) {
	plan, projected, pending, cursor, offset := parkedV2(t, true)
	if cursor.PendingInstructionVersion != contextbrief.CompactVersion || !cursor.RetryPending {
		t.Fatalf("cursor did not retain the compact retry: %+v", cursor)
	}
	req, used, err := resumeChunk(t, plan, projected, cursor, offset)
	if err != nil {
		t.Fatal(err)
	}
	if used != cursor.PendingSourceBytes || !policyJSONEqual(capturePolicyRequest(req), capturePolicyRequest(pending)) || !matchesSummaryPendingDigest(cursor, req) {
		t.Fatalf("resumed request is not the parked one: used %d, saved %d", used, cursor.PendingSourceBytes)
	}
	if req.ContextPreparationInstructions != contextbrief.CompactSummaryInstruction || !req.ContextSummaryRetry {
		t.Fatal("resumed request lost the compact instruction")
	}
	format := sentSummaryFormat(plan.SourceView, req.ContextPreparationInstructions)
	if format.version != contextbrief.CompactVersion || format.sha256 != contextbrief.Digest(contextbrief.CompactSummaryInstruction) {
		t.Fatalf("receipt format = %s %s", format.version, format.sha256)
	}
	attrs := checkBrief("REQUESTS: x", format).attrs()
	if attrs[0] != "instruction_version" || attrs[1] != contextbrief.CompactVersion {
		t.Fatalf("receipt attrs = %v", attrs[:4])
	}
}

// A cursor without the retained version means the full instruction: the
// attributed chunker's request, receipts naming brief-v1.
func TestResumedV2SummaryWithoutRetainedVersionUsesFullInstruction(t *testing.T) {
	plan, projected, _, cursor, offset := parkedV2(t, false)
	if cursor.PendingInstructionVersion != "" {
		t.Fatalf("full instruction retained a version: %q", cursor.PendingInstructionVersion)
	}
	req, used, err := resumeChunk(t, plan, projected, cursor, offset)
	if err != nil {
		t.Fatal(err)
	}
	want, wantUsed, _, wantErr := nextAttributedSummaryChunk(projectedRetry(projected), "rolling", plan.Source, offset,
		resumeTestBudget.inputLimit(cursor.pendingOutputTokens()), cursor.pendingOutputTokens())
	if wantErr != nil || req.ContextPreparationInstructions != contextSummaryInstruction || used != wantUsed ||
		!policyJSONEqual(capturePolicyRequest(req), capturePolicyRequest(want)) {
		t.Fatalf("full-instruction resume is not the attributed chunker's request: used %d want %d, %v", used, wantUsed, wantErr)
	}
	if !strings.Contains(req.Command.Input.Blocks[1].Text, "ATTRIBUTION (source fragment)") {
		t.Fatal("a v2 resume must use the attributed chunker")
	}
	if v := sentSummaryFormat(plan.SourceView, req.ContextPreparationInstructions).version; v != contextbrief.Version {
		t.Fatalf("receipt version = %s", v)
	}
}

// A compact cursor whose frozen bytes no longer rebuild the parked request is
// refused, not dispatched as some other request.
func TestResumedCompactRetryRefusesRequestThatDiffersFromParked(t *testing.T) {
	plan, projected, _, cursor, offset := parkedV2(t, true)
	cursor.PendingRequestDigest = strings.Repeat("0", 64)
	if _, _, err := resumeChunk(t, plan, projected, cursor, offset); err == nil || !strings.Contains(err.Error(), "parked request digest") {
		t.Fatalf("err = %v", err)
	}
	cursor.PendingSourceBytes = len(plan.Source)
	if _, _, err := resumeChunk(t, plan, projected, cursor, offset); err == nil {
		t.Fatal("out-of-bounds pending size must be refused")
	}
}

// Legacy parks keep ef0e2c986's chunker and prompt byte-for-byte; a compact
// retry cannot be pending on them.
func TestResumedLegacySummaryChunkIsUnchanged(t *testing.T) {
	park, outer, projected, job := loadLegacyPark(t)
	cursor := *park.State.Summary
	plan, _, err := requalifyPolicySummarySource(cursor, park.State, outer, projected, nil, cursor.KeepTailTokens, job)
	if err != nil {
		t.Fatal(err)
	}
	budget, err := cursor.summaryBudget()
	if err != nil {
		t.Fatal(err)
	}
	base := projected
	base.ContextSummaryRetry = cursor.RetryPending
	out := cursor.pendingOutputTokens()
	got, used, _, err := resumedSummaryChunk(base, plan, cursor, cursor.RollingSummary, cursor.SourceOffset, budget, out, false)
	want, wantUsed, _, wantErr := nextContextSummaryChunkWithin(base, plan.SourceView, cursor.RollingSummary, plan.Source[cursor.SourceOffset:], budget.inputLimit(out), out)
	if err != nil || wantErr != nil || used != wantUsed || !policyJSONEqual(capturePolicyRequest(got), capturePolicyRequest(want)) || !matchesSummaryPendingDigest(cursor, got) {
		t.Fatalf("legacy chunk changed: %d vs %d bytes, %v / %v", used, wantUsed, err, wantErr)
	}
	if got.ContextPreparationInstructions != legacyContextSummaryInstruction {
		t.Fatal("legacy resume left its frozen prompt")
	}
	if v := sentSummaryFormat(plan.SourceView, got.ContextPreparationInstructions).version; v != legacySummaryInstructionVersion {
		t.Fatalf("legacy receipt version = %s", v)
	}
	if _, _, _, err = resumedSummaryChunk(base, plan, cursor, cursor.RollingSummary, cursor.SourceOffset, budget, out, true); err == nil {
		t.Fatal("compact retry on a legacy view must be refused")
	}
}

func projectedRetry(projected seam.DispatchRequest) seam.DispatchRequest {
	projected.ContextSummaryRetry = true
	return projected
}

// resumeFixture resumes the join run's parked request at an index with an unused grant.
type resumeFixture struct {
	a        *Authority
	job      *dispatchJob
	state    policyCheckpointState
	run      *joinRun
	cursor   policySummaryCursor
	requests []seam.DispatchRequest
	logs     bytes.Buffer
}

func newResumeFixture(t *testing.T, run *joinRun, index int, firstBrief string) *resumeFixture {
	t.Helper()
	f := &resumeFixture{run: run, cursor: roundTrip(t, run.parks[index])}
	prepared, err := contextplan.Project(run.requests[index], nil)
	if err != nil {
		t.Fatal(err)
	}
	outer := capturePolicyRequest(run.outer)
	cursor := f.cursor
	f.state = policyCheckpointState{Pending: capturePolicyRequest(prepared), Canonical: capturePolicyRequest(run.requests[index]),
		Summary: &cursor, Outer: &outer, UsageAttemptIDs: append([]seam.OpaqueID(nil), run.job.usageAttemptIDs...)}
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		f.requests = append(f.requests, req)
		_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: firstBrief}}}})
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
	}}
	f.a = samplingAuthority(&samplingUsage{})
	f.a.log = slog.New(slog.NewTextHandler(&f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.a.store = &keyframeContextStore{}
	f.job = samplingTurnJob(adapter)
	f.job.cmd = run.outer.Command
	f.job.usageAttemptIDs = append([]seam.OpaqueID(nil), run.job.usageAttemptIDs...)
	f.job.policyStream = newSequencedSink(&fakeSink{}, seam.ConfigRevisionInt(1), f.job.op, f.job.cmd, "stream")
	f.job.policyResume = &seam.PolicyParkResume{ParkID: "park"}
	return f
}

func (f *resumeFixture) resume() error {
	f.state.Summary = &f.cursor
	_, err := f.a.resumePolicySummary(context.Background(), f.job, f.job.provider.adapter, f.run.outer, f.state)
	return err
}

// restoreLoopWaits mirrors runPolicyRestore's branch (policy_restore_dispatch.go:71-77):
// only an error that is not a settle case, with the grant unused, reaches waitPolicyDependency.
func restoreLoopWaits(job *dispatchJob, err error) bool {
	if job.policyResume == nil || errors.Is(err, context.Canceled) || job.policySuspended {
		return false
	}
	return !(isRetiredSummaryView(err) || isUnqualifiedSummaryBudget(err) || isUnmatchedSummarySource(err))
}

type failingParentStore struct{ keyframeContextStore }

func (*failingParentStore) LoadContextCheckpoint(context.Context, seam.ContextCheckpointTarget) (*seam.ContextCheckpoint, error) {
	return nil, errors.New("store is down")
}

// Retained progress that cannot be rebuilt settles typed and never takes the
// restore loop's dependency wait, whatever part of it is wrong.
func TestResumeSettlesPermanentMismatchTypedNeverWaits(t *testing.T) {
	normal := runJoin(t, 8192, func(n int, _ seam.DispatchRequest) bool { return n == 2 }, steadyBrief)
	compact := runJoin(t, 4096, func(n int, req seam.DispatchRequest) bool {
		return n > 1 && req.ContextPreparationInstructions != contextbrief.CompactSummaryInstruction
	}, steadyBrief)
	zeros := strings.Repeat("0", 64)
	for _, tc := range []struct {
		name, want string
		run        *joinRun
		mutate     func(f *resumeFixture)
	}{
		{"retained request digest differs", "pending request digest differs", normal, func(f *resumeFixture) { f.cursor.PendingRequestDigest = zeros }},
		{"retained compact request digest differs", "pending request digest differs", compact, func(f *resumeFixture) { f.cursor.PendingRequestDigest = zeros }},
		{"continuation incomplete", "continuation is incomplete", normal, func(f *resumeFixture) { f.state.Outer = nil }},
		{"different accepted head", "different accepted head", normal, func(f *resumeFixture) { f.job.cmd.ConversationHeadID = "other-head" }},
		{"checkpoint store cannot reload", "cannot reload the parent", normal, func(f *resumeFixture) { f.a.store = nil }},
		{"parent checkpoint changed", "parent context checkpoint changed", normal, func(f *resumeFixture) { f.cursor.ParentCheckpointID = "gone" }},
		{"completed attempts differ from the operation", "do not match the stored operation", normal, func(f *resumeFixture) { f.job.usageAttemptIDs = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t, tc.run, 2, "unused")
			tc.mutate(f)
			err := f.resume()
			var typed seam.TypedError
			if !errors.As(err, &typed) || !isUnmatchedSummarySource(err) || typed.Code != seam.CodeContextSummaryFailed {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(typed.UnderlyingCause.Message, tc.want) {
				t.Fatalf("cause %q lacks %q", typed.UnderlyingCause.Message, tc.want)
			}
			if restoreLoopWaits(f.job, err) || len(f.requests) != 0 {
				t.Fatalf("a permanent mismatch must settle, not wait or dispatch (waits %v, requests %d)", restoreLoopWaits(f.job, err), len(f.requests))
			}
		})
	}
	// The one deliberate dependency: a failed checkpoint read may be retried by the loop.
	f := newResumeFixture(t, normal, 2, "unused")
	f.a.store = &failingParentStore{}
	if err := f.resume(); err == nil || isUnmatchedSummarySource(err) || !restoreLoopWaits(f.job, err) {
		t.Fatalf("a failed checkpoint read should remain a dependency wait: %v", err)
	}
}

// The retained first request goes out exactly as parked, and a later chunk
// that cannot fit once that request was admitted settles typed with its real
// cause. The grant is nil because admission clears it (policy_admission.go:106-112);
// this harness has no park authority, so it starts after admission.
func TestResumeSendsParkedRequestThenSettlesLaterNoFitTyped(t *testing.T) {
	normal := runJoin(t, 8192, func(n int, _ seam.DispatchRequest) bool { return n == 2 }, steadyBrief)
	f := newResumeFixture(t, normal, 2, "REQUESTS: "+strings.Repeat("a long rolling summary line. ", 3000))
	f.job.policyResume = nil
	err := f.resume()
	if len(f.requests) != 1 || !matchesSummaryPendingDigest(f.cursor, f.requests[0]) {
		t.Fatalf("first dispatch is not the parked request: %d requests, err %v", len(f.requests), err)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeContextSummaryFailed || typed.UnderlyingCause.Reason != "window_too_small" ||
		!strings.Contains(typed.UnderlyingCause.Message, errContextSummaryFraming.Error()) {
		t.Fatalf("later no-fit did not settle as a typed framing failure with its cause: %v", err)
	}
	if restoreLoopWaits(f.job, err) {
		t.Fatal("a post-admission no-fit must settle, not wait")
	}
	if lines := joinLogLines(f.logs.String(), "message: resumed summary chunk could not be fitted"); len(lines) != 1 || !strings.Contains(lines[0], "level=ERROR") || !strings.Contains(lines[0], "decision=fail_resume") {
		t.Fatalf("fail_resume receipt: %v", lines)
	}
}
