package conversation

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func appendTestStore(t *testing.T) (*Store, seam.LiveControlTarget) {
	t.Helper()
	s := &Store{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	target := seam.LiveControlTarget{PrincipalID: "principal", OperationID: seam.NewOpaqueID(), TraceID: "trace",
		AcceptedCommandID: "accepted-command", AcceptedReceiptID: "receipt",
		Conversation: seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), HeadID: seam.NewOpaqueID(), Generation: 1},
		MessageID:    "message", UsageAttemptID: "usage", ControlGeneration: 1, ConfigRevision: seam.ConfigRevisionInt(1)}
	t.Cleanup(func() {
		work.mu.Lock()
		delete(work.turns, target.OperationID)
		work.mu.Unlock()
	})
	return s, target
}

// A sequence the host already retained is a replay: skipped without comparing
// content. The next new sequence appends; a gap or a revision ahead of what is
// retained is refused because it would break the contiguous order being
// written. The append itself looks nothing up: this store has no admitted
// dispatch and no usage attribution for the operation.
func TestWorkingTurnAppendSkipsRetainedSequences(t *testing.T) {
	ctx := context.Background()
	s, target := appendTestStore(t)
	link := seam.WorkingTurnControlLink{InboxItemID: "inbox-item", CommandID: "steer", ReceiptID: "steer-receipt", QueueSequence: 1,
		Boundary: "tool_round", DeliveryUsageAttemptID: "delivery-usage"}
	first := seam.WorkingTurn{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("correction"),
		SourceUsageAttemptID: target.UsageAttemptID, ControlLinks: []seam.WorkingTurnControlLink{link}}
	revision, err := s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, Turns: []seam.WorkingTurn{first}})
	if err != nil || revision != 1 {
		t.Fatalf("first append revision=%d err=%v", revision, err)
	}
	changed := first
	changed.Content = seam.TextContent("different")
	revision, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, Turns: []seam.WorkingTurn{changed}})
	if err != nil || revision != 1 {
		t.Fatalf("replay of a retained sequence revision=%d err=%v", revision, err)
	}
	second := seam.WorkingTurn{Sequence: 2, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("answer")}
	revision, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, ExpectedRevision: 1, Turns: []seam.WorkingTurn{second}})
	if err != nil || revision != 2 {
		t.Fatalf("next sequence revision=%d err=%v", revision, err)
	}
	revision, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, Turns: []seam.WorkingTurn{first, second}})
	if err != nil || revision != 2 {
		t.Fatalf("full replay revision=%d err=%v", revision, err)
	}
	gap := seam.WorkingTurn{Sequence: 4, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("late")}
	if _, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, ExpectedRevision: 2, Turns: []seam.WorkingTurn{gap}}); err == nil {
		t.Fatal("a sequence after a gap was accepted")
	}
	ahead := seam.WorkingTurn{Sequence: 6, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("ahead")}
	if _, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, ExpectedRevision: 5, Turns: []seam.WorkingTurn{ahead}}); err == nil {
		t.Fatal("an expected revision ahead of retained context was accepted")
	}
	work.mu.Lock()
	rows := appendWorkingSnapshot(work.turns[target.OperationID])
	work.mu.Unlock()
	if len(rows) != 2 || rows[0].turn.Content.Blocks[0].Text != "correction" || rows[1].turn.Content.Blocks[0].Text != "answer" {
		t.Fatalf("retained rows after replay=%d", len(rows))
	}
}

func TestWorkingTurnAppendKeepsItsBound(t *testing.T) {
	ctx := context.Background()
	s, target := appendTestStore(t)
	if _, err := s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target}); err == nil {
		t.Fatal("an empty append was accepted")
	}
	turns := make([]seam.WorkingTurn, maxWorkingTurnsPerAppend+1)
	for i := range turns {
		turns[i] = seam.WorkingTurn{Sequence: uint64(i) + 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("x")}
	}
	if _, err := s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, Turns: turns}); err == nil {
		t.Fatal("an append past the turn bound was accepted")
	}
}

// workingTurnInboxFixture builds an accepted operation with two pending inbox
// items for the inbox/control writer tests in this package.
type workingTurnUsageFixture map[seam.OpaqueID]seam.UsageAttemptView

func (f workingTurnUsageFixture) AttemptsByID(_ context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	var out []seam.UsageAttemptView
	for _, id := range ids {
		if v, ok := f[id]; ok {
			out = append(out, v)
		}
	}
	return out, nil
}
func (workingTurnUsageFixture) AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, nil
}

func workingTurnInboxFixture(t *testing.T) (*Store, seam.LiveControlTarget, []seam.InboxItem) {
	t.Helper()
	s, coordinate, items := claimFixture(t)
	op := seam.NewOpaqueID()
	target := seam.LiveControlTarget{PrincipalID: "principal", OperationID: op, TraceID: "trace", AcceptedCommandID: "accepted-command",
		AcceptedReceiptID: "receipt", Conversation: coordinate, MessageID: "message", UsageAttemptID: "usage", ControlGeneration: 1,
		ConfigRevision: seam.ConfigRevisionInt(1)}
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: coordinate.ConversationID,
		Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: target.PrincipalID}}}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: op}, ReceiptID: target.AcceptedReceiptID,
		MessageID: target.MessageID, ConversationID: coordinate.ConversationID, State: seam.AcceptanceAccepted}
	if err := admitDispatchIntent(dispatchIntent{OperationID: string(op), Accepted: accepted, Origin: origin}); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	base := seam.UsageAttribution{AttemptID: target.UsageAttemptID, OperationID: op, TraceID: target.TraceID, CommandID: target.AcceptedCommandID,
		MessageID: target.MessageID, MessageGeneration: target.MessageGeneration, ConversationID: coordinate.ConversationID,
		HeadID: coordinate.HeadID, Generation: coordinate.Generation, StandingAgentID: coordinate.StandingAgentID,
		ConfigRevision: target.ConfigRevision, SelectedBinding: target.Binding, CredentialReferenceID: target.CredentialReferenceID,
		CredentialGeneration: target.CredentialGeneration, CredentialSource: target.CredentialSource, DispatchOrdinal: 1, AdmittedAt: at}
	delivery := base
	delivery.AttemptID, delivery.DispatchOrdinal, delivery.AdmittedAt = "delivery-usage", 2, at.Add(time.Second)
	usageSource.mu.Lock()
	previous := usageSource.source
	usageSource.source = workingTurnUsageFixture{base.AttemptID: {Attribution: base}, delivery.AttemptID: {Attribution: delivery}}
	usageSource.mu.Unlock()
	f := s.flight()
	f.mu.Lock()
	if f.live == nil {
		f.live = make(map[seam.OpaqueID]*liveRecord)
	}
	f.live["steer"] = &liveRecord{cmd: seam.LiveControlCommand{CommandID: "steer", ReceiptID: "steer-receipt", Action: seam.LiveControlSteer,
		Target: target, State: seam.LiveControlDelivered}, principal: target.PrincipalID}
	f.mu.Unlock()
	t.Cleanup(func() {
		usageSource.mu.Lock()
		usageSource.source = previous
		usageSource.mu.Unlock()
		journal.mu.Lock()
		delete(journal.intents, string(op))
		journal.mu.Unlock()
		work.mu.Lock()
		delete(work.turns, op)
		work.mu.Unlock()
	})
	return s, target, items
}
