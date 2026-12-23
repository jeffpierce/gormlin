package message

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// legacyParkFixtureRequest is the outer request the testdata park was captured
// from. testdata/legacy_summary_park_ef0e2c986.json was written by running this
// same builder in a tree at ef0e2c986 (the build Jeff ran before brief-v2):
// that build's serializer, prompt, fitting and cursor capture, after one
// completed chunk, with the second chunk pending.
func legacyParkFixtureRequest() seam.DispatchRequest {
	text := func(s string) seam.Content {
		return seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: s}}}
	}
	at := time.Date(2026, 12, 2, 18, 35, 0, 0, time.UTC)
	human := &seam.TranscriptProvenance{Kind: seam.TranscriptSourceHuman}
	var entries []seam.TranscriptEntry
	for i := 1; i <= 3; i++ {
		accepted := at.Add(time.Duration(i) * time.Minute)
		resp := text(strings.Repeat("Assistant answer "+string(rune('A'+i))+" with path internal/x.go and id run-"+string(rune('0'+i))+". ", 30))
		entries = append(entries, seam.TranscriptEntry{ConversationGeneration: i, MessageID: seam.OpaqueID("msg-" + string(rune('0'+i))),
			OperationID: seam.OpaqueID("op-" + string(rune('0'+i))), Input: text(strings.Repeat("Operator request "+string(rune('0'+i))+": fix the thing exactly. ", 30)),
			Response: &resp, CreatedAt: accepted.Add(30 * time.Second), AcceptedAt: &accepted, Provenance: human})
	}
	cmd := seam.SendCommand{ConversationID: "conv-1", ConversationHeadID: "head-3",
		ExpectedConversationGeneration: 3, MessageID: "msg-4", Input: text("Carry on.")}
	cmd.OperationID = "op-4"
	return seam.DispatchRequest{
		Command:         cmd,
		History:         seam.Transcript{Conversation: seam.Conversation{ConversationID: "conv-1", HeadID: "head-3", Generation: 3}, Entries: entries},
		SkillsIndex:     "Skills available to you: alpha (does alpha things), beta (does beta things).",
		RequestSettings: &seam.ModelRequestSettings{MaxTokens: 4096},
	}
}

type legacyPark struct {
	SourceSHA256    string                `json:"source_sha256"`
	SourceBytes     int                   `json:"source_bytes"`
	FirstChunkBytes int                   `json:"first_chunk_bytes"`
	State           policyCheckpointState `json:"state"`
}

func loadLegacyPark(t *testing.T) (legacyPark, seam.DispatchRequest, seam.DispatchRequest, *dispatchJob) {
	t.Helper()
	raw, err := os.ReadFile("testdata/legacy_summary_park_ef0e2c986.json")
	if err != nil {
		t.Fatal(err)
	}
	var park legacyPark
	if err = json.Unmarshal(raw, &park); err != nil || park.State.Summary == nil || park.State.Outer == nil {
		t.Fatalf("park unreadable: %v", err)
	}
	outer, err := restorePolicyRequest(*park.State.Outer, legacyParkFixtureRequest())
	if err != nil {
		t.Fatal(err)
	}
	projected, err := contextplan.Project(outer, nil)
	if err != nil {
		t.Fatal(err)
	}
	return park, outer, projected, &dispatchJob{cmd: outer.Command}
}

// A summary parked by ef0e2c986 requalifies on this build with that build's
// serializer, prompt and fitting, and continues at its saved offset.
func TestLegacyParkedSummaryResumesAtSavedOffset(t *testing.T) {
	// SHA-256 of ef0e2c986's contextSummaryInstruction, from git show ef0e2c986:internal/message/context_summary.go.
	if got := legacySummaryFormat.sha256; got != "da39bd5fdc276ab84efda2d712405f1e88859ef919dc7cddd90976eb9fc168ef" {
		t.Fatalf("the frozen legacy prompt changed: %s", got)
	}
	park, outer, projected, job := loadLegacyPark(t)
	for _, name := range []string{contextplan.SourceViewHistorical, contextplan.SourceViewCanonical, "cursor without a view"} {
		cursor := *park.State.Summary
		cursor.SourceView = name
		if name == "cursor without a view" {
			cursor.SourceView, cursor.PreparedSourceDigest = "", ""
		}
		plan, pending, err := requalifyPolicySummarySource(cursor, park.State, outer, projected, nil, cursor.KeepTailTokens, job)
		if err != nil {
			t.Fatalf("%s: legacy park did not requalify: %v", name, err)
		}
		sum := sha256.Sum256([]byte(plan.Source))
		if hex.EncodeToString(sum[:]) != park.SourceSHA256 || len(plan.Source) != park.SourceBytes || !contextplan.LegacySourceView(plan.SourceView) {
			t.Fatalf("%s: source differs from ef0e2c986's: view %s, %d bytes", name, plan.SourceView, len(plan.Source))
		}
		if !policyJSONEqual(capturePolicyRequest(pending), park.State.Pending) {
			t.Fatalf("%s: requalified pending request differs from the frozen one", name)
		}
		budget, err := cursor.summaryBudget()
		if err != nil {
			t.Fatal(err)
		}
		out := cursor.pendingOutputTokens()
		remaining := plan.Source[cursor.SourceOffset:]
		again, used, _, err := nextContextSummaryChunkWithin(projected, plan.SourceView, cursor.RollingSummary, remaining, budget.inputLimit(out), out)
		if err != nil || used != cursor.PendingSourceBytes || !cursor.pendingRequestMatches(again) {
			t.Fatalf("%s: pending chunk at offset %d not rebuilt exactly: %d bytes, %v", name, cursor.SourceOffset, used, err)
		}
		if again.ContextPreparationInstructions != legacyContextSummaryInstruction || again.SkillsIndex == "" {
			t.Fatalf("%s: a legacy chunk must keep ef0e2c986's prompt and skills index", name)
		}
		next, _, _, err := nextContextSummaryChunkWithin(projected, plan.SourceView, "updated rolling summary", remaining[used:], budget.inputLimit(out), out)
		if err != nil || next.ContextPreparationInstructions != legacyContextSummaryInstruction {
			t.Fatalf("%s: the chunk after the pending one left the legacy format: %v", name, err)
		}
		if cursor.SourceOffset != park.FirstChunkBytes {
			t.Fatalf("%s: saved offset %d, first chunk %d", name, cursor.SourceOffset, park.FirstChunkBytes)
		}
	}
}

// A park whose frozen data no longer matches fails the held turn by name, with
// each view's mismatch in the typed cause, instead of waiting forever.
func TestUnmatchedParkedSummaryFailsTypedWithCause(t *testing.T) {
	park, outer, projected, job := loadLegacyPark(t)
	cursor := *park.State.Summary
	cursor.PendingRequestDigest = strings.Repeat("0", 64)
	_, _, err := requalifyPolicySummarySource(cursor, park.State, outer, projected, nil, cursor.KeepTailTokens, job)
	var typed seam.TypedError
	if !errors.As(err, &typed) || !isUnmatchedSummarySource(err) || typed.Code != seam.CodeContextSummaryFailed {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(typed.UnderlyingCause.Message, contextplan.SourceViewHistorical+": pending request digest differs") {
		t.Fatalf("cause dropped: %q", typed.UnderlyingCause.Message)
	}
}

// New summaries use the attributed view: who wrote each block and when.
func TestNewSummarySourceNamesAuthorsAndTimes(t *testing.T) {
	plan, err := contextplan.Prepare(legacyParkFixtureRequest(), nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if plan.SourceView != contextplan.SourceViewOnce || !strings.Contains(plan.Source, `"input_author":"operator"`) ||
		!strings.Contains(plan.Source, `"at":"2026-12-02T18:36:00Z"`) || !strings.Contains(plan.Source, `"author":"assistant"`) {
		t.Fatalf("view %s source lacks attribution: %.400s", plan.SourceView, plan.Source)
	}
	req := contextSummaryRequest(plan.Request, plan.SourceView, "", "x", 512)
	if req.SkillsIndex != "" || req.ContextPreparationInstructions != contextSummaryInstruction {
		t.Fatal("a brief-v2 summary request must carry the brief prompt and no skills index")
	}
}
