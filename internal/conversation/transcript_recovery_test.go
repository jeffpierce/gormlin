package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFailedTurnRecoverySurvivesRestartWithoutCommittingHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "recovery.db")
	l, err := ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ep, err := s.OpenEndpoint(ctx, "recovery-test")
	if err != nil {
		t.Fatal(err)
	}
	resume, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "open-recovery", Endpoint: ep}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.AttachmentCoordinate{Endpoint: ep, AttachmentID: resume.Attachment.AttachmentID,
		AttachmentRevision: resume.Attachment.Revision, ConversationID: route.Target.ConversationID}
	stamp := time.Now().UTC()
	command := seam.SendCommand{CommandID: "failed-command", ConversationID: route.Target.ConversationID,
		StandingAgentID: route.Target.StandingAgentID, ConversationHeadID: route.Target.HeadID,
		ExpectedConversationGeneration: route.Target.Generation, MessageID: "failed-message",
		// A long accepted input must not consume the record before the later
		// observed tool completion is rendered.
		Input: seam.TextContent("RECOVERY-INPUT-CANARY" + strings.Repeat("x", 38000)), Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord}}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "failed-operation", CreatedAt: stamp},
		CommandID: command.CommandID, ConversationID: command.ConversationID, State: seam.AcceptanceAccepted,
		SelectedBinding: seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
			RouteTypeID: "type", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	if err := s.BeginDispatch(ctx, command, accepted); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDispatchStarted(ctx, accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	appendStream := func(key string, event seam.StreamEvent) {
		event.SchemaVersion = seam.SchemaStreamEvent
		event.OperationID = accepted.OperationID
		event.CreatedAt = stamp
		body, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.AppendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: command.ConversationID},
			OperationID: accepted.OperationID, SchemaVersion: seam.SchemaStreamEvent, EventKey: key, Payload: body, CreatedAt: stamp})
		if err != nil {
			t.Fatal(err)
		}
	}
	text := seam.TextContent("RECOVERY-TEXT-CANARY")
	appendStream("stream:0", seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &text})
	finishedID := "finished-tool"
	appendStream("stream:provider-finished", seam.StreamEvent{EventType: seam.StreamToolStarted, ProviderItemID: &finishedID,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
			Data: json.RawMessage(`{"tool_call_id":"finished-tool","name":"fs","arguments":{}}`)}}}})
	appendStream("stream:1", seam.StreamEvent{EventType: seam.StreamToolStarted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: "finished-tool", Name: "fs", Arguments: json.RawMessage(`{"action":"read"}`)}})
	appendStream("stream:2", seam.StreamEvent{EventType: seam.StreamToolCompleted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: "finished-tool", Result: &seam.ToolResult{
			ToolCallID: "finished-tool", Content: seam.TextContent("RECOVERY-RESULT-CANARY")}}})
	appendStream("stream:3", seam.StreamEvent{EventType: seam.StreamToolStarted,
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: "unfinished-tool", Name: "exec", Arguments: json.RawMessage(`{"command":"maybe"}`)}})
	unmatchedID := "proposal-only"
	appendStream("stream:provider-unmatched", seam.StreamEvent{EventType: seam.StreamToolStarted, ProviderItemID: &unmatchedID,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
			Data: json.RawMessage(`{"tool_call_id":"proposal-only","name":"clock","arguments":{}}`)}}}})
	openaiID := "openai-proposal"
	appendStream("stream:provider-openai", seam.StreamEvent{EventType: seam.StreamToolStarted, ProviderItemID: &openaiID,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
			ToolCall: &seam.ToolCall{ID: seam.OpaqueID(openaiID), Name: "browser", Arguments: json.RawMessage(`{"action":"read_page"}`)}}}}})
	errDetail := &seam.TypedError{Message: "RECOVERY-ERROR-CANARY"}
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: accepted.OperationID,
		CreatedAt: stamp, Causal: seam.Causal{ConversationID: command.ConversationID, MessageID: command.MessageID}},
		ConversationID: command.ConversationID, MessageID: command.MessageID, Outcome: seam.OutcomeFailed,
		ConversationHeadID: command.ConversationHeadID, ConversationGeneration: command.ExpectedConversationGeneration,
		ReceiptID: "failed-receipt", Error: errDetail}
	receipt := seam.Receipt{Envelope: result.Envelope, ReceiptID: result.ReceiptID, CommandID: command.CommandID,
		Outcome: seam.OutcomeFailed, Error: errDetail}
	if err := s.RecordTerminal(ctx, receipt, result); err != nil {
		t.Fatal(err)
	}
	// A different active attempt at the same head is a negative control.
	active := command
	active.CommandID = "active-command"
	active.MessageID = "active-message"
	active.Input = seam.TextContent("ACTIVE-INPUT-MUST-STAY-OUT")
	activeAccepted := accepted
	activeAccepted.OperationID = "active-operation"
	activeAccepted.CommandID = active.CommandID
	if err := s.BeginDispatch(ctx, active, activeAccepted); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err = ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	transcript, err := NewStore(l, nil).LoadTranscript(ctx, command.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if transcript.Conversation.HeadID != route.Target.HeadID || transcript.Conversation.Generation != route.Target.Generation || len(transcript.Entries) != 0 {
		t.Fatal("failed turn advanced committed history")
	}
	if transcript.Recovery == nil || transcript.Recovery.AttemptCount != 1 || transcript.Recovery.Truncated {
		t.Fatalf("missing exact failed attempt: %+v", transcript.Recovery)
	}
	previous := transcript.Recovery.Previous
	if previous == nil || previous.Outcome != seam.OutcomeFailed || !previous.ToolCountsKnown ||
		previous.ToolCalls != 2 || previous.ToolReturned != 1 || previous.ToolUnknown != 1 ||
		!previous.LastMessageAt.Equal(stamp) {
		t.Fatalf("previous failed turn lost measured tool state: %+v", previous)
	}
	for _, want := range []string{"Gormlin harness recovery", "RECOVERY-INPUT-CANARY", "RECOVERY-TEXT-CANARY",
		"RECOVERY-RESULT-CANARY", "RECOVERY-ERROR-CANARY", "unfinished-tool", "outcome unknown",
		"provider requested tool: call=\"proposal-only\"", "provider requested tool: call=\"openai-proposal\"",
		"initial_arguments=\"{\\\"action\\\":\\\"read_page\\\"}\"", "matching host start unobserved",
		"Saved frame coverage:", "paired provider proposals are deliberately not expanded", "field truncated"} {
		if !strings.Contains(transcript.Recovery.Text, want) {
			t.Fatalf("recovery lacks %s: %s", want, transcript.Recovery.Text)
		}
	}
	if strings.Contains(transcript.Recovery.Text, "provider requested tool: call=\"finished-tool\"") ||
		strings.Contains(transcript.Recovery.Text, "tool start: unknown (missing payload)") {
		t.Fatalf("matched provider proposal was rendered as a duplicate or opaque start: %s", transcript.Recovery.Text)
	}
	if strings.Contains(transcript.Recovery.Text, "ACTIVE-INPUT-MUST-STAY-OUT") {
		t.Fatal("active attempt leaked into recovery")
	}
	wire, err := json.Marshal(transcript)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), "RECOVERY-INPUT-CANARY") {
		t.Fatal("host-only recovery leaked into transcript JSON")
	}
}

func TestRecoveryFrameGuideDistinguishesUnprintedFromUnreturned(t *testing.T) {
	var contiguous recoveryBuilder
	appendRecoveryFrameGuide(&contiguous, []recoveryFrame{{seq: 10}, {seq: 11}, {seq: 12}})
	if !strings.Contains(contiguous.String(), "conversation sequences 10-12") ||
		strings.Contains(contiguous.String(), "were not returned") {
		t.Fatalf("contiguous saved rows were called missing: %s", contiguous.String())
	}
	var gap recoveryBuilder
	appendRecoveryFrameGuide(&gap, []recoveryFrame{{seq: 10}, {seq: 11}, {seq: 15}})
	if !strings.Contains(gap.String(), "Conversation sequences 12-14 were not returned for this attempt") ||
		!strings.Contains(gap.String(), "contents are unknown in this projection") {
		t.Fatalf("actual per-attempt sequence gap was hidden: %s", gap.String())
	}
}

func TestProviderToolProposalRequiresExactRetainedIdentity(t *testing.T) {
	id := "provider-call"
	event := seam.StreamEvent{EventType: seam.StreamToolStarted, ProviderItemID: &id,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
			Data: json.RawMessage(`{"tool_call_id":"provider-call","name":"clock","arguments":{}}`)}}}}
	if proposal, ok := readProviderToolProposal(event); !ok || proposal.id != seam.OpaqueID(id) || proposal.name != "clock" {
		t.Fatalf("valid provider observation was not recognized: %+v, %t", proposal, ok)
	}
	wrongID := "another-call"
	event.ProviderItemID = &wrongID
	if _, ok := readProviderToolProposal(event); ok {
		t.Fatal("mismatched provider item and call ID was accepted")
	}
	event.ProviderItemID = &id
	event.Delta.Blocks[0].Data = json.RawMessage(`{"tool_call_id":"provider-call","name":"clock"}`)
	if _, ok := readProviderToolProposal(event); ok {
		t.Fatal("missing initial arguments were treated as a complete provider observation")
	}
	event.Delta.Blocks[0].Data = nil
	event.Delta.Blocks[0].ToolCall = &seam.ToolCall{ID: seam.OpaqueID(id), Name: "clock", Arguments: json.RawMessage(`{}`)}
	if proposal, ok := readProviderToolProposal(event); !ok || proposal.id != seam.OpaqueID(id) {
		t.Fatalf("typed provider observation was not recognized: %+v, %t", proposal, ok)
	}
}
