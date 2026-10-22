package message

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAutomaticContextPlanRetriesWithoutEstimatedTail(t *testing.T) {
	input := seam.TextContent("accepted input")
	req := seam.DispatchRequest{
		Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "operation"}, ConversationID: "conversation", Input: input},
		History: seam.Transcript{Conversation: seam.Conversation{Generation: 1}, Entries: []seam.TranscriptEntry{{
			ConversationGeneration: 1, Input: seam.TextContent(strings.Repeat("retained history ", 2500)),
		}}},
	}
	checkpoint := &seam.ContextCheckpoint{ID: "prior", ConversationID: "conversation", CoveredGeneration: 0, Summary: "prior summary"}
	selection, err := prepareContextSourcePlan(req, checkpoint, 25_000, true)
	if err != nil {
		t.Fatal(err)
	}
	if selection.initialSourceBytes != 0 || !selection.fallbackAttempted || selection.plan.Source == "" {
		t.Fatalf("automatic empty-tail plan was not retried: initial_bytes=%d fallback=%t final_bytes=%d",
			selection.initialSourceBytes, selection.fallbackAttempted, len(selection.plan.Source))
	}
	if selection.plan.CoveredGeneration != 1 || len(req.History.Entries) != 1 || req.History.Entries[0].Input.Blocks[0].Text == "" {
		t.Fatal("fallback changed accepted history or failed to cover its exact head")
	}
}

func TestAutomaticContextPlanReportsNoEligibleSourceAfterFallback(t *testing.T) {
	req := seam.DispatchRequest{Command: seam.SendCommand{ConversationID: "conversation", Input: seam.TextContent("current")},
		History: seam.Transcript{Conversation: seam.Conversation{Generation: 3}}}
	selection, err := prepareContextSourcePlan(req, nil, 25_000, true)
	if err != nil {
		t.Fatal(err)
	}
	if selection.initialSourceBytes != 0 || !selection.fallbackAttempted || selection.plan.Source != "" {
		t.Fatalf("no-source disposition changed: initial_bytes=%d fallback=%t final_bytes=%d",
			selection.initialSourceBytes, selection.fallbackAttempted, len(selection.plan.Source))
	}
	if selection.plan.CoveredGeneration != 3 {
		t.Fatalf("no-source plan did not retain accepted head coordinate: covered=%d", selection.plan.CoveredGeneration)
	}
}
