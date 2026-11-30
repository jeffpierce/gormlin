package conversation

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type childCloseoutPanicLogger struct{}

func (childCloseoutPanicLogger) Enabled(context.Context, slog.Level) bool { return true }
func (childCloseoutPanicLogger) Handle(context.Context, slog.Record) error {
	panic("closeout logger panic")
}
func (p childCloseoutPanicLogger) WithAttrs([]slog.Attr) slog.Handler { return p }
func (p childCloseoutPanicLogger) WithGroup(string) slog.Handler      { return p }

// Probe synchronous owner reentry without blocking the notification callback.
type childJobNotificationProbe struct {
	calls   int
	blocked string
	store   *Store
	parent  seam.OpaqueID
	err     error
}

func (p *childJobNotificationProbe) Changed(_ seam.StateTopic, _ string, _ int64) {
	p.calls++
	if !childJobMu.TryLock() {
		p.blocked = "childJobMu"
		return
	}
	childJobMu.Unlock()
	if !childCloseoutMu.TryLock() {
		p.blocked = "childCloseoutMu"
		return
	}
	childCloseoutMu.Unlock()
	if !hub.action.TryLock() {
		p.blocked = "hub.action"
		return
	}
	hub.action.Unlock()
	_, err := p.store.ReadChildResultCaptureRefusals(context.Background(), seam.ChildResultCaptureRefusalRequest{ParentConversationID: p.parent})
	if err != nil && p.err == nil {
		p.err = err
	}
}

func TestChildJobNotificationsLeaveOwnerLocks(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent"}
	child := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "child"}
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	first, closeout := seam.NewOpaqueID(), seam.NewOpaqueID()
	for _, id := range []seam.OpaqueID{first, closeout} {
		if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: id, Producer: producer, Child: child, Destination: parent}}); err != nil {
			t.Fatal(err)
		}
	}
	op, rollover := seam.NewOpaqueID(), seam.NewOpaqueID()
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1,
		ChildWorkOriginID: closeout, Producer: producer, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: op, ReceiptID: seam.NewOpaqueID()}}
	if err = s.recordChildResultDurable(obs); err != nil {
		t.Fatal(err)
	}
	hub.mu.Lock()
	hub.rollovers[rollover] = &rolloverRecord{view: seam.ContextRollover{CommandID: rollover, Phase: "started"}, start: seam.ContextRolloverStart{CommandID: rollover, SourceOperationID: op}, preparing: true}
	hub.rolloverOrder = append(hub.rolloverOrder, rollover)
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		delete(hub.rollovers, rollover)
		for i, id := range hub.rolloverOrder {
			if id == rollover {
				hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
				break
			}
		}
		hub.mu.Unlock()
	})
	probe := &childJobNotificationProbe{store: s, parent: parent.ConversationID}
	h.Jobs.SetStateChangeSink(probe)
	if err = s.retainUnenrolledChild(ctx, first, errors.New("fixture")); err != nil {
		t.Fatal(err)
	}
	source := seam.ChildResultSource{Kind: childSourceConversation, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID()}
	cmd := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ChildWorkOriginID: first, Source: source}
	refusal := seam.ChildResultCaptureRefusal{SchemaVersion: seam.ChildResultCaptureRefusalSchema, RefusalID: seam.NewOpaqueID(), CommandID: cmd.CommandID,
		ChildWorkOriginID: first, ParentConversationID: parent.ConversationID, Parent: parent, Child: child, Source: source,
		Decision: "refused_terminal", Code: seam.CodeProtocolUnqualified, CauseType: "fixture", Cause: "fixture", CreatedAt: time.Now().UTC()}
	if _, fresh, saveErr := s.persistCaptureRefusal(ctx, producer, cmd, refusal); saveErr != nil || !fresh {
		t.Fatalf("refusal fresh=%v err=%v", fresh, saveErr)
	}
	newOrigin := seam.NewOpaqueID()
	if _, err = s.restoreChildAssignment(ctx, childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: newOrigin, Producer: producer, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	if err = s.PreparePendingContextRollovers(ctx); err != nil {
		t.Fatal(err)
	}
	if probe.calls != 4 || probe.blocked != "" || probe.err != nil {
		t.Fatalf("calls=%d blocked=%s reentry=%v", probe.calls, probe.blocked, probe.err)
	}
}

func TestCloseoutNotificationOnOwnerPanic(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent"}
	child := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "child"}
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	origin, op, rollover := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: producer, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1,
		ChildWorkOriginID: origin, Producer: producer, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: op, ReceiptID: seam.NewOpaqueID()}}
	if err = s.recordChildResultDurable(obs); err != nil {
		t.Fatal(err)
	}
	hub.mu.Lock()
	hub.rollovers[rollover] = &rolloverRecord{view: seam.ContextRollover{CommandID: rollover, Phase: "started"}, start: seam.ContextRolloverStart{CommandID: rollover, SourceOperationID: op}, preparing: true}
	hub.rolloverOrder = append(hub.rolloverOrder, rollover)
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		delete(hub.rollovers, rollover)
		for i, id := range hub.rolloverOrder {
			if id == rollover {
				hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
				break
			}
		}
		hub.mu.Unlock()
	})
	probe := &childJobNotificationProbe{store: s, parent: parent.ConversationID}
	h.Jobs.SetStateChangeSink(probe)
	s.log = slog.New(childCloseoutPanicLogger{})
	var recovered any
	func() { defer func() { recovered = recover() }(); _ = s.PreparePendingContextRollovers(ctx) }()
	if recovered != "closeout logger panic" || probe.calls != 1 || probe.blocked != "" || probe.err != nil {
		t.Fatalf("panic=%v calls=%d blocked=%s reentry=%v", recovered, probe.calls, probe.blocked, probe.err)
	}
}
