package message

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func retainedCursorFor(t *testing.T, request seam.DispatchRequest) policySummaryCursor {
	t.Helper()
	job := &dispatchJob{}
	plan := contextplan.Plan{Source: "abcdef", SourceView: contextplan.SourceViewAttributed}
	if err := retainPolicySummaryCursor(job, plan, nil, request, "def", "", 3, 0, contextSummaryBudget{}, 10, 0, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(job.policySummary)
	if err != nil {
		t.Fatal(err)
	}
	var out policySummaryCursor
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRetainedCursorKeepsCompactRetryInstruction(t *testing.T) {
	compact := seam.DispatchRequest{ContextSummaryRetry: true, ContextPreparationInstructions: contextbrief.CompactSummaryInstruction}
	cursor := retainedCursorFor(t, compact)
	if cursor.PendingInstructionVersion != contextbrief.CompactVersion || !cursor.RetryPending {
		t.Fatalf("compact retry not retained: %+v", cursor)
	}
	if isCompact, known := cursor.pendingInstruction(); !isCompact || !known {
		t.Fatalf("pendingInstruction = %v,%v", isCompact, known)
	}
	// A retry that used the full instruction, and a plain chunk, stay "full".
	for _, req := range []seam.DispatchRequest{
		{ContextSummaryRetry: true, ContextPreparationInstructions: "full instruction"},
		{ContextPreparationInstructions: contextbrief.CompactSummaryInstruction},
	} {
		if c := retainedCursorFor(t, req); c.PendingInstructionVersion != "" {
			t.Fatalf("version %q retained for %+v", c.PendingInstructionVersion, req)
		}
	}
}

func TestRetainedCursorBindsPromptDigest(t *testing.T) {
	compact := seam.DispatchRequest{ContextSummaryRetry: true, ContextPreparationInstructions: contextbrief.CompactSummaryInstruction}
	full := seam.DispatchRequest{ContextSummaryRetry: true, ContextPreparationInstructions: "full instruction"}
	c, f := retainedCursorFor(t, compact), retainedCursorFor(t, full)
	if c.PendingDigestVersion != PendingDigestV2 || f.PendingDigestVersion != PendingDigestV2 {
		t.Fatalf("versions = %q, %q, want %q", c.PendingDigestVersion, f.PendingDigestVersion, PendingDigestV2)
	}
	if c.PendingRequestDigest == "" || c.PendingRequestDigest == f.PendingRequestDigest {
		t.Fatalf("digests must differ for the same span: %q vs %q", c.PendingRequestDigest, f.PendingRequestDigest)
	}
	if !c.pendingRequestMatches(compact) || c.pendingRequestMatches(full) || !f.pendingRequestMatches(full) {
		t.Fatal("round-tripped cursor must match only its own prompt")
	}
}

func TestOldCursorWithoutInstructionVersionMeansFull(t *testing.T) {
	var cursor policySummaryCursor
	if err := json.Unmarshal([]byte(`{"source_digest":"x","retry_pending":true,"chunk_index":2}`), &cursor); err != nil {
		t.Fatal(err)
	}
	if compact, known := cursor.pendingInstruction(); compact || !known {
		t.Fatalf("old cursor = compact %v known %v, want full and known", compact, known)
	}
	// A full-instruction cursor writes nothing new, so older readers see the same wire.
	raw, err := json.Marshal(policySummaryCursor{})
	if err != nil || strings.Contains(string(raw), "pending_instruction_version") {
		t.Fatalf("empty version must be omitted from the wire: %s %v", raw, err)
	}
}

func TestUnknownInstructionVersionIsNotKnown(t *testing.T) {
	cursor := policySummaryCursor{RetryPending: true, PendingInstructionVersion: "garbage-v9"}
	if compact, known := cursor.pendingInstruction(); compact || known {
		t.Fatalf("garbage version = compact %v known %v, want known=false", compact, known)
	}
}
