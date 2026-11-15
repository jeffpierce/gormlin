package conversation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type localUsageReentry struct {
	store                *Store
	item, op, newAttempt seam.OpaqueID
	actor                seam.LiveControlActor
	mu                   sync.Mutex
	calls                []seam.OpaqueID
	mutationErr          error
	at                   time.Time
}

func (s *localUsageReentry) AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, errors.New("unexpected operation lookup")
}
func (s *localUsageReentry) AttemptsByID(ctx context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	s.mu.Lock()
	s.calls = append(s.calls, ids[0])
	first := len(s.calls) == 1
	s.mu.Unlock()
	if first {
		done := make(chan error, 1)
		go func() {
			if err := s.store.BindInboxAttempt(ctx, []seam.OpaqueID{s.item}, s.op, s.newAttempt); err != nil {
				done <- err
				return
			}
			done <- s.store.Finish(ctx, s.actor, s.item, seam.LiveControlResult{State: seam.LiveControlIssued, Issued: true, FinishedAt: time.Now().UTC()})
		}()
		select {
		case err := <-done:
			if err != nil {
				s.mu.Lock()
				s.mutationErr = err
				s.mu.Unlock()
				return nil, err
			}
		case <-time.After(3 * time.Second):
			return nil, errors.New("reentrant owners blocked")
		}
	}
	at := s.at
	if first {
		at = at.Add(-time.Hour)
	}
	return []seam.UsageAttemptView{{Attribution: seam.UsageAttribution{OperationID: s.op}, DispatchedAt: &at}}, nil
}
func TestLocalInboxUsageReentryAndIdentityRecheck(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	id, op := seam.NewOpaqueID(), seam.NewOpaqueID()
	oldAttempt, newAttempt := seam.NewOpaqueID(), seam.NewOpaqueID()
	actor := seam.LiveControlActor{PrincipalID: "operator"}
	target := seam.LiveControlTarget{OperationID: op, Conversation: from}
	f := s.flight()
	f.mu.Lock()
	f.live = make(map[seam.OpaqueID]*liveRecord)
	f.inbox[id] = &inboxRecord{item: seam.InboxItem{ItemID: id, ConversationID: from.ConversationID, State: "preparing", OperationID: op, Revision: 1, CreatedAt: time.Now().UTC()}, attempt: oldAttempt}
	f.live[id] = &liveRecord{cmd: seam.LiveControlCommand{CommandID: id, Action: seam.LiveControlSteer, Actor: actor, OriginalActor: actor, Target: target, State: seam.LiveControlEffectReserved}, principal: actor.PrincipalID}
	f.mu.Unlock()
	source := &localUsageReentry{store: s, item: id, op: op, newAttempt: newAttempt, actor: actor, at: time.Now().UTC().Add(-time.Minute)}
	usageSource.mu.Lock()
	previous := usageSource.source
	usageSource.source = source
	usageSource.mu.Unlock()
	defer func() { usageSource.mu.Lock(); usageSource.source = previous; usageSource.mu.Unlock() }()
	localFinish(t, func() error { return s.FinishInbox(ctx, []seam.OpaqueID{id}, op, seam.InboxStateDelivered, "") })
	source.mu.Lock()
	calls := append([]seam.OpaqueID(nil), source.calls...)
	mutationErr := source.mutationErr
	source.mu.Unlock()
	if mutationErr != nil {
		t.Fatalf("owner mutation: %v", mutationErr)
	}
	if len(calls) != 2 || calls[0] != oldAttempt || calls[1] != newAttempt {
		t.Fatalf("lookup calls %v", calls)
	}
	f.mu.Lock()
	r := f.inbox[id]
	command := f.live[id].cmd
	transitions := len(f.live[id].transitions)
	f.mu.Unlock()
	if r.item.State != seam.InboxStateDelivered || command.Result == nil || command.Result.SteerDelivery == nil || command.Result.SteerDelivery.DeliveryUsageAttemptID != newAttempt || !command.Result.SteerDelivery.HandedAt.Equal(source.at) || transitions != 2 {
		t.Fatalf("item=%+v control=%+v transitions=%d", r.item, command, transitions)
	}
}

type localUnavailableUsage struct{}

func (localUnavailableUsage) AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, errors.New("unavailable")
}
func (localUnavailableUsage) AttemptsByID(context.Context, []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, errors.New("unavailable")
}

func TestLocalInboxUsageUnavailableUsesFinishTime(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	id, op := seam.NewOpaqueID(), seam.NewOpaqueID()
	f := s.flight()
	f.mu.Lock()
	f.live = map[seam.OpaqueID]*liveRecord{id: {cmd: seam.LiveControlCommand{CommandID: id, Action: seam.LiveControlSteer, State: seam.LiveControlEffectReserved}}}
	f.inbox[id] = &inboxRecord{item: seam.InboxItem{ItemID: id, ConversationID: from.ConversationID, State: "preparing", OperationID: op, Revision: 1}, attempt: seam.NewOpaqueID()}
	f.mu.Unlock()
	usageSource.mu.Lock()
	previous := usageSource.source
	usageSource.source = localUnavailableUsage{}
	usageSource.mu.Unlock()
	defer func() { usageSource.mu.Lock(); usageSource.source = previous; usageSource.mu.Unlock() }()
	before := time.Now().UTC()
	if err := s.FinishInbox(ctx, []seam.OpaqueID{id}, op, seam.InboxStateDelivered, ""); err != nil {
		t.Fatal(err)
	}
	after := time.Now().UTC()
	f.mu.Lock()
	result := f.live[id].cmd.Result
	f.mu.Unlock()
	if result == nil || result.SteerDelivery == nil || result.SteerDelivery.HandedAt.Before(before) || result.SteerDelivery.HandedAt.After(after) {
		t.Fatalf("fallback result %+v", result)
	}
}
