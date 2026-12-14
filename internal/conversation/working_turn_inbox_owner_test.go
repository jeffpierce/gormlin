package conversation

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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

func fixtureSteerLink() seam.WorkingTurnControlLink {
	return seam.WorkingTurnControlLink{CommandID: "steer", ReceiptID: "steer-receipt", QueueSequence: 1,
		Boundary: "tool_round", DeliveryUsageAttemptID: "delivery-usage"}
}

func TestWorkingTurnInboxOwnerAndExactReplay(t *testing.T) {
	ctx := context.Background()
	s, target, items := workingTurnInboxFixture(t)
	forged := fixtureSteerLink()
	forged.InboxItemID = items[0].ItemID
	turn := seam.WorkingTurn{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("correction"),
		SourceUsageAttemptID: target.UsageAttemptID, ControlLinks: []seam.WorkingTurnControlLink{forged}}
	if _, err := s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, Turns: []seam.WorkingTurn{turn}}); err == nil {
		t.Fatal("generic append accepted a new host-owned inbox item")
	}
	batch, err := s.PrepareInboxTurn(ctx, target, 0)
	if err != nil || batch.Turn == nil || len(batch.Turn.ControlLinks) != len(items) {
		t.Fatalf("host preparation: %+v err=%v", batch, err)
	}
	revision, err := s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, Turns: []seam.WorkingTurn{*batch.Turn}})
	if err != nil || revision != 1 {
		t.Fatalf("exact host-linked replay revision=%d err=%v", revision, err)
	}
	changed := *batch.Turn
	changed.Content = seam.TextContent("different")
	if _, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, Turns: []seam.WorkingTurn{changed}}); err == nil {
		t.Fatal("changed host-linked replay accepted")
	}
	turn.Sequence, turn.ControlLinks = 2, []seam.WorkingTurnControlLink{fixtureSteerLink()}
	revision, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, ExpectedRevision: 1, Turns: []seam.WorkingTurn{turn}})
	if err != nil || revision != 2 {
		t.Fatalf("legacy steer receipt revision=%d err=%v", revision, err)
	}
	revision, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, ExpectedRevision: 1, Turns: []seam.WorkingTurn{turn}})
	if err != nil || revision != 2 {
		t.Fatalf("legacy steer replay revision=%d err=%v", revision, err)
	}
	turn.Sequence, turn.ControlLinks = 3, []seam.WorkingTurnControlLink{forged}
	if _, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, ExpectedRevision: 2, Turns: []seam.WorkingTurn{turn}}); err == nil {
		t.Fatal("generic append attached an inbox link after a retained turn")
	}
	turn.Role, turn.ControlLinks = seam.WorkingTurnAssistant, nil
	revision, err = s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, ExpectedRevision: 2, Turns: []seam.WorkingTurn{turn}})
	if err != nil || revision != 3 {
		t.Fatalf("ordinary provider turn revision=%d err=%v", revision, err)
	}
}

func TestWorkingTurnInboxCannotCrossClaimAbort(t *testing.T) {
	ctx := context.Background()
	s, target, items := workingTurnInboxFixture(t)
	scope, flush := stateNotificationScope(ctx)
	f := s.flight()
	f.mu.Lock()
	claim, err := s.beginInboxClaimLocked(scope, f, items, target.OperationID, "tool_round", 1)
	if err != nil {
		f.mu.Unlock()
		flush()
		t.Fatal(err)
	}
	if !inboxClaimStillPreExposureLocked(f, claim) {
		f.mu.Unlock()
		flush()
		t.Fatal("new claim unexpectedly exposed")
	}
	// Keep flight.mu after the no-exposure observation, exactly while the
	// generic append would otherwise be able to insert a forged item link.
	link := fixtureSteerLink()
	link.InboxItemID = items[0].ItemID
	turn := seam.WorkingTurn{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("forged"),
		SourceUsageAttemptID: target.UsageAttemptID, ControlLinks: []seam.WorkingTurnControlLink{link}}
	done := make(chan error, 1)
	go func() {
		_, e := s.AppendWorkingTurns(ctx, seam.WorkingTurnAppend{Target: target, Turns: []seam.WorkingTurn{turn}})
		done <- e
	}()
	select {
	case appendErr := <-done:
		var typed seam.TypedError
		if !errors.As(appendErr, &typed) || typed.UnderlyingCause.Type != "working_turn_inbox_owner" {
			err = fmt.Errorf("unexpected generic append result: %w", appendErr)
		}
	case <-time.After(10 * time.Second):
		err = fmt.Errorf("generic append blocked during claim abort")
	}
	if err == nil {
		s.abortInboxClaimLocked(scope, f, claim, "test")
	}
	f.mu.Unlock()
	flush()
	if err != nil {
		t.Fatal(err)
	}
	assertClaimsAborted(t, s, target.Conversation, target.OperationID, items)
	work.mu.Lock()
	rows := len(work.turns[target.OperationID])
	work.mu.Unlock()
	if rows != 0 {
		t.Fatalf("generic append left %d exposed turns", rows)
	}
}
