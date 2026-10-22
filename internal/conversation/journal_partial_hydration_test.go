package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type partialHydrationFixture struct {
	store      *Store
	ledger     *ledger.Ledger
	database   string
	attachment seam.AttachmentCoordinate
	route      seam.ConversationCoordinate
}

func openPartialHydrationFixture(t *testing.T) partialHydrationFixture {
	t.Helper()
	ctx := context.Background()
	database := filepath.Join(t.TempDir(), "partial-hydration.db")
	l, err := ledger.Open(ctx, database, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "partial-hydration-test-host")
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "partial-hydration-resume", Endpoint: endpoint},
		ConversationID:     route.Target.ConversationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	return partialHydrationFixture{store: s, ledger: l, database: database, route: route.Target,
		attachment: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: resumed.Attachment.AttachmentID,
			AttachmentRevision: resumed.Attachment.Revision, ConversationID: route.Target.ConversationID}}
}

func (f partialHydrationFixture) begin(t *testing.T, operation, command, message string, input seam.Content) (seam.SendCommand, time.Time) {
	t.Helper()
	stamp := time.Now().UTC()
	cmd := seam.SendCommand{Envelope: seam.Envelope{OperationID: seam.OpaqueID(operation)},
		CommandID: seam.OpaqueID(command), ConversationID: f.route.ConversationID,
		StandingAgentID: f.route.StandingAgentID, ConversationHeadID: f.route.HeadID,
		ExpectedConversationGeneration: f.route.Generation, MessageID: seam.OpaqueID(message), MessageGeneration: f.route.Generation + 1,
		Input: input, Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.attachment}}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.OpaqueID(operation), CreatedAt: stamp},
		Input: &input, CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, StandingAgentID: cmd.StandingAgentID,
		ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration,
		MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, State: seam.AcceptanceAccepted}
	if err := f.store.BeginDispatch(context.Background(), cmd, accepted); err != nil {
		t.Fatal(err)
	}
	if err := f.store.MarkDispatchStarted(context.Background(), accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	return cmd, stamp
}

func (f partialHydrationFixture) append(t *testing.T, cmd seam.SendCommand, stamp time.Time, key, schema string, value any) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.AppendFrame(context.Background(), seam.ConversationFrame{
		FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID}, OperationID: cmd.OperationID,
		SchemaVersion: schema, EventKey: key, Payload: body, CreatedAt: stamp,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestHydrationKeepsTerminalEvidenceButDoesNotReplayCommittedPartial(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	input := seam.TextContent("cancelled input")
	cmd, stamp := f.begin(t, "cancelled-op", "cancelled-command", "cancelled-message", input)
	delta := seam.TextContent("partial provider text")
	f.append(t, cmd, stamp, "stream:0", seam.SchemaStreamEvent, seam.StreamEvent{
		Envelope:  seam.Envelope{SchemaVersion: seam.SchemaStreamEvent, OperationID: cmd.OperationID, CreatedAt: stamp},
		EventType: seam.StreamContentDelta, Delta: &delta,
	})
	typed := seam.TypedError{Code: seam.CodeCancelled, Phase: seam.PhaseProvider, Message: "cancelled"}
	f.append(t, cmd, stamp, "error", seam.SchemaErrorEvent, seam.ErrorEvent{
		Envelope:  seam.Envelope{SchemaVersion: seam.SchemaErrorEvent, OperationID: cmd.OperationID, CreatedAt: stamp},
		MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, Error: typed,
	})
	call := seam.ToolCall{ID: "tool-1", Name: "lookup", Arguments: json.RawMessage(`{"q":"retained"}`)}
	toolResult := seam.ToolResult{ToolCallID: call.ID, Content: seam.TextContent("retained tool detail")}
	response := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolUse, ToolCall: &call},
		{Type: seam.ContentBlockToolResult, ToolResult: &toolResult},
		{Type: seam.ContentBlockText, Text: "This turn was stopped before it finished. The completed work above is kept."},
	}}
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID,
		Causal: seam.Causal{ConversationID: cmd.ConversationID, CommandID: cmd.CommandID, MessageID: cmd.MessageID}, CreatedAt: stamp},
		StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID, MessageID: cmd.MessageID,
		MessageGeneration: cmd.MessageGeneration, Outcome: seam.OutcomeCancelled, Response: &response,
		Error: &typed, ReceiptID: "cancelled-receipt", ConversationHeadID: cmd.ConversationHeadID,
		ConversationGeneration: f.route.Generation}
	receipt := seam.Receipt{Envelope: result.Envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID, Outcome: seam.OutcomeCancelled}
	if _, err := f.store.CommitPartial(ctx, result, receipt, input); err != nil {
		t.Fatal(err)
	}

	loaded, err := f.store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil || len(loaded.Entries) != 1 {
		t.Fatalf("durable transcript entries=%d err=%v; want the committed partial pair", len(loaded.Entries), err)
	}
	if loaded.Entries[0].OperationID != cmd.OperationID {
		t.Fatalf("committed cancelled assistant operation ID=%q; want %q", loaded.Entries[0].OperationID, cmd.OperationID)
	}
	blocks := loaded.Entries[0].Response.Blocks
	if len(blocks) != 3 || blocks[0].ToolCall == nil || blocks[1].ToolResult == nil || blocks[1].ToolResult.Content.Blocks[0].Text != "retained tool detail" {
		t.Fatalf("committed partial tool detail was lost: %+v", blocks)
	}
	page, err := f.store.ReadFrames(ctx, f.attachment, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Frames) != 4 {
		t.Fatalf("immutable frame count=%d; want accepted, stream, error, and result frames", len(page.Frames))
	}
	hydrated, err := f.store.HydrateConversation(ctx, f.attachment)
	if err != nil {
		t.Fatal(err)
	}
	if len(hydrated.Transcript.Entries) != 1 || len(hydrated.PendingFrames) != 2 {
		t.Fatalf("hydrated transcript=%d pending frames=%d; want one pair plus terminal result/error only", len(hydrated.Transcript.Entries), len(hydrated.PendingFrames))
	}
	seenResult, seenError := false, false
	for _, frame := range hydrated.PendingFrames {
		seenResult = seenResult || frame.EventKey == "result"
		seenError = seenError || frame.EventKey == "error"
		if frame.EventKey == "accepted" || frame.SchemaVersion == seam.SchemaStreamEvent {
			t.Fatalf("committed transcript content is replayable from hydration: %+v", frame)
		}
	}
	if !seenResult || !seenError {
		t.Fatalf("terminal cancellation evidence missing: result=%v error=%v", seenResult, seenError)
	}
}

func TestHydrationRetainsFramesForUncommittedFailure(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	input := seam.TextContent("uncommitted failure input")
	cmd, stamp := f.begin(t, "failed-op", "failed-command", "failed-message", input)
	delta := seam.TextContent("observed before failure")
	f.append(t, cmd, stamp, "stream:0", seam.SchemaStreamEvent, seam.StreamEvent{
		Envelope:  seam.Envelope{SchemaVersion: seam.SchemaStreamEvent, OperationID: cmd.OperationID, CreatedAt: stamp},
		EventType: seam.StreamContentDelta, Delta: &delta,
	})
	typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Message: "rejected"}
	f.append(t, cmd, stamp, "error", seam.SchemaErrorEvent, seam.ErrorEvent{
		Envelope:  seam.Envelope{SchemaVersion: seam.SchemaErrorEvent, OperationID: cmd.OperationID, CreatedAt: stamp},
		MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, Error: typed,
	})
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID,
		Causal: seam.Causal{ConversationID: cmd.ConversationID, CommandID: cmd.CommandID, MessageID: cmd.MessageID}, CreatedAt: stamp},
		ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, Outcome: seam.OutcomeFailed,
		ReceiptID: "failed-receipt", Error: &typed}
	receipt := seam.Receipt{Envelope: result.Envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID, Outcome: seam.OutcomeFailed}
	if err := f.store.RecordTerminal(ctx, receipt, result); err != nil {
		t.Fatal(err)
	}
	hydrated, err := f.store.HydrateConversation(ctx, f.attachment)
	if err != nil {
		t.Fatal(err)
	}
	if len(hydrated.Transcript.Entries) != 0 || len(hydrated.PendingFrames) != 4 {
		t.Fatalf("uncommitted failure transcript=%d frames=%d; want no pair and full terminal evidence", len(hydrated.Transcript.Entries), len(hydrated.PendingFrames))
	}
	seenStream, seenError, seenResult := false, false, false
	for _, frame := range hydrated.PendingFrames {
		seenStream = seenStream || frame.SchemaVersion == seam.SchemaStreamEvent
		seenError = seenError || frame.EventKey == "error"
		seenResult = seenResult || frame.EventKey == "result"
	}
	if !seenStream || !seenError || !seenResult {
		t.Fatalf("uncommitted failure evidence missing: stream=%v error=%v result=%v", seenStream, seenError, seenResult)
	}
}
