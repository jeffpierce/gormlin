package message

import (
	"encoding/json"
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
	format := resumedSummaryFormat(plan.SourceView, req.ContextPreparationInstructions)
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
	if v := resumedSummaryFormat(plan.SourceView, req.ContextPreparationInstructions).version; v != contextbrief.Version {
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
	if v := resumedSummaryFormat(plan.SourceView, got.ContextPreparationInstructions).version; v != legacySummaryInstructionVersion {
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
