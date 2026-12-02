package message

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type v2Park struct {
	cursor    policySummaryCursor
	state     policyCheckpointState
	outer     seam.DispatchRequest
	projected seam.DispatchRequest
	job       *dispatchJob
	plan      contextplan.Plan
	pending   seam.DispatchRequest
}

// legacy is the cursor as a park from before pending-v2 retained it: no digest
// version, and a digest that does not cover the instruction text. Capture now
// writes pending-v2 (p.cursor), so the legacy cursor is built here explicitly.
func (p v2Park) legacy(t *testing.T) policySummaryCursor {
	t.Helper()
	digest, err := PendingRequestDigest("", p.pending)
	if err != nil {
		t.Fatal(err)
	}
	cursor := p.cursor
	cursor.PendingDigestVersion, cursor.PendingRequestDigest = "", hex.EncodeToString(digest[:])
	return cursor
}

// newPark is the cursor the real capture retained, which must be pending-v2.
func (p v2Park) newPark(t *testing.T) policySummaryCursor {
	t.Helper()
	if p.cursor.PendingDigestVersion != PendingDigestV2 {
		t.Fatalf("capture retained digest version %q, want %q", p.cursor.PendingDigestVersion, PendingDigestV2)
	}
	return p.cursor
}

// parkV2 parks the second attributed chunk the way a summary run would:
// fitted by the attributed chunker, or, for compact, retried under the compact
// instruction at half the output reserve over the same span.
func parkV2(t *testing.T, compact bool) v2Park {
	t.Helper()
	outer := legacyParkFixtureRequest()
	projected, err := contextplan.Project(outer, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := contextplan.Prepare(outer, nil, 1, contextplan.SourceViewAttributed)
	if err != nil {
		t.Fatal(err)
	}
	const window, output = int64(2600), int64(512)
	budget := contextSummaryBudget{Window: window, ProviderWindow: window, PreparationWindow: window, KeepTail: 1, FinalFitLimit: window, Scale: 1}
	if !budget.valid() {
		t.Fatal("test budget is not valid")
	}
	const summary = "earlier summary"
	_, first, _, err := nextAttributedSummaryChunk(projected, "", plan.Source, 0, budget.inputLimit(output), output)
	if err != nil {
		t.Fatal(err)
	}
	pendingOutput := output
	base := projected
	if compact {
		pendingOutput, base.ContextSummaryRetry = output/2, true
	}
	pending, consumed, _, err := nextAttributedSummaryChunk(base, summary, plan.Source, first, budget.inputLimit(pendingOutput), pendingOutput)
	if err != nil || first+consumed >= len(plan.Source) {
		t.Fatalf("source must hold three chunks: first %d consumed %d of %d: %v", first, consumed, len(plan.Source), err)
	}
	if compact {
		pending.ContextPreparationInstructions = contextbrief.CompactSummaryInstruction
	}
	job := &dispatchJob{cmd: outer.Command}
	if err = retainPolicySummaryCursor(job, plan, nil, pending, plan.Source[first:], summary, consumed, 1, budget, output, 0, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	prepared, err := contextplan.Project(pending, nil)
	if err != nil {
		t.Fatal(err)
	}
	state := policyCheckpointState{Pending: capturePolicyRequest(prepared), Canonical: capturePolicyRequest(pending)}
	return v2Park{cursor: *job.policySummary, state: state, outer: outer, projected: projected, job: job, plan: plan, pending: pending}
}

func (p v2Park) requalify(cursor policySummaryCursor) (contextplan.Plan, seam.DispatchRequest, error) {
	return requalifyPolicySummarySource(cursor, p.state, p.outer, p.projected, nil, cursor.KeepTailTokens, p.job)
}

func TestV2FullParkedChunkRequalifies(t *testing.T) {
	p := parkV2(t, false)
	if p.cursor.PendingInstructionVersion != "" || p.cursor.SourceView != contextplan.SourceViewAttributed || p.cursor.SourceOffset == 0 {
		t.Fatalf("unexpected cursor: %+v", p.cursor)
	}
	plan, pending, err := p.requalify(p.cursor)
	if err != nil {
		t.Fatalf("v2 full park did not requalify: %v", err)
	}
	if plan.SourceView != contextplan.SourceViewAttributed || pending.ContextPreparationInstructions != contextSummaryInstruction {
		t.Fatalf("view %s, instruction full=%v", plan.SourceView, pending.ContextPreparationInstructions == contextSummaryInstruction)
	}
	if !strings.Contains(pending.Command.Input.Blocks[1].Text, `"at":`) {
		t.Fatal("the rebuilt chunk is not the attributed text")
	}
}

func TestV2CompactParkedChunkRequalifies(t *testing.T) {
	p := parkV2(t, true)
	if p.cursor.PendingInstructionVersion != contextbrief.CompactVersion || !p.cursor.RetryPending {
		t.Fatalf("compact retry not retained: %+v", p.cursor)
	}
	legacy := p.legacy(t)
	_, pending, err := p.requalify(legacy)
	if err != nil {
		t.Fatalf("v2 compact park did not requalify: %v", err)
	}
	if pending.ContextPreparationInstructions != contextbrief.CompactSummaryInstruction || !pending.ContextSummaryRetry {
		t.Fatal("the rebuilt chunk lost the compact instruction")
	}
	// A legacy-version cursor's digest does not cover the instruction text, so
	// the retained field alone decides which instruction the requalified request
	// carries: an equal-span marker removal still swaps compact for full.
	unmarked := legacy
	unmarked.PendingInstructionVersion = ""
	if _, full, err := p.requalify(unmarked); err != nil || full.ContextPreparationInstructions != contextSummaryInstruction {
		t.Fatalf("an unmarked retry must rebuild with the full instruction: %v", err)
	}
}

// A new park (pending-v2, written by the real capture) binds the instruction:
// the same marker removal is refused.
func TestV2CompactParkedChunkNewVersionRefusesMarkerSwap(t *testing.T) {
	p := parkV2(t, true)
	cursor := p.newPark(t)
	if _, pending, err := p.requalify(cursor); err != nil || pending.ContextPreparationInstructions != contextbrief.CompactSummaryInstruction {
		t.Fatalf("intact pending-v2 compact park did not requalify: %v", err)
	}
	cursor.PendingInstructionVersion = ""
	_, _, err := p.requalify(cursor)
	var typed seam.TypedError
	if !isUnmatchedSummarySource(err) || !errors.As(err, &typed) || !strings.Contains(typed.UnderlyingCause.Message, `pending request digest differs (digest version "pending-v2")`) {
		t.Fatalf("stripped marker on a pending-v2 cursor was not refused as unmatched: %v", err)
	}
}

func TestV2FullParkedChunkNewVersionRequalifies(t *testing.T) {
	p := parkV2(t, false)
	if _, pending, err := p.requalify(p.newPark(t)); err != nil || pending.ContextPreparationInstructions != contextSummaryInstruction {
		t.Fatalf("intact pending-v2 full park did not requalify: %v", err)
	}
	// An unknown digest version is refused by name, never read as legacy.
	cursor := p.newPark(t)
	cursor.PendingDigestVersion = "pending-v9"
	_, _, err := p.requalify(cursor)
	var typed seam.TypedError
	if !isUnmatchedSummarySource(err) || !errors.As(err, &typed) || !strings.Contains(typed.UnderlyingCause.Message, "unknown pending digest version") {
		t.Fatalf("unknown digest version: %v", err)
	}
}

func TestTamperedV2CursorSettlesTypedUnmatched(t *testing.T) {
	for _, tc := range []struct {
		name    string
		compact bool
		tamper  func(*policySummaryCursor)
		cause   string
	}{
		{"digest", false, func(c *policySummaryCursor) { c.PendingRequestDigest = strings.Repeat("0", 64) }, "pending request digest differs"},
		{"full span", false, func(c *policySummaryCursor) { c.PendingSourceBytes-- }, "pending chunk refits to"},
		{"compact span", true, func(c *policySummaryCursor) { c.PendingSourceBytes -= 2 }, "pending request"},
		{"compact digest", true, func(c *policySummaryCursor) { c.PendingRequestDigest = strings.Repeat("0", 64) }, "pending request digest differs"},
		{"unknown instruction", true, func(c *policySummaryCursor) { c.PendingInstructionVersion = "garbage-v9" }, "unknown pending instruction version"},
		{"compact retry flag cleared", true, func(c *policySummaryCursor) { c.RetryPending = false }, "canonical pending request differs"},
	} {
		p := parkV2(t, tc.compact)
		cursor := p.cursor
		tc.tamper(&cursor)
		_, _, err := p.requalify(cursor)
		var typed seam.TypedError
		if !isUnmatchedSummarySource(err) || !errors.As(err, &typed) || typed.Code != seam.CodeContextSummaryFailed ||
			!strings.Contains(typed.UnderlyingCause.Message, contextplan.SourceViewAttributed+": ") || !strings.Contains(typed.UnderlyingCause.Message, tc.cause) {
			t.Fatalf("%s: err = %v", tc.name, err)
		}
	}
}

// A v1 view never retries compact, so a compact marker on one is refused by
// name; without the marker the ef0e2c986 park requalifies as before.
func TestLegacyViewKeepsLegacyRebuildAndRefusesCompactMarker(t *testing.T) {
	park, outer, projected, job := loadLegacyPark(t)
	cursor := *park.State.Summary
	if _, _, err := requalifyPolicySummarySource(cursor, park.State, outer, projected, nil, cursor.KeepTailTokens, job); err != nil {
		t.Fatalf("legacy park did not requalify: %v", err)
	}
	cursor.RetryPending, cursor.PendingInstructionVersion = true, contextbrief.CompactVersion
	_, _, err := requalifyPolicySummarySource(cursor, park.State, outer, projected, nil, cursor.KeepTailTokens, job)
	var typed seam.TypedError
	if !isUnmatchedSummarySource(err) || !errors.As(err, &typed) || !strings.Contains(typed.UnderlyingCause.Message, "legacy source view") {
		t.Fatalf("err = %v", err)
	}
}
