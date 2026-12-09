package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// scopeFixture is a conversation with two woken items queued (a goal wake and
// a Jobs result) and the person's own message after them.
func scopeFixture(t *testing.T) (*Store, seam.ConversationCoordinate, []seam.InboxItem, seam.InboxItem) {
	t.Helper()
	s, target, woken := claimFixture(t)
	person, err := s.SubmitInbox(context.Background(), localGateCommand(target.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	if !person.IsDirectOperatorInput() {
		t.Fatalf("the person's message is not direct input: %+v", person)
	}
	for _, item := range woken {
		if item.IsDirectOperatorInput() {
			t.Fatalf("woken item read as the person's input: %+v", item)
		}
	}
	return s, target, woken, person
}

func assertStillPending(t *testing.T, s *Store, items []seam.InboxItem) {
	t.Helper()
	for _, item := range items {
		if got, ok := s.ReadInboxItem(item.ItemID); !ok || got.State != seam.InboxStatePending {
			t.Fatalf("held item %s left the queue: %+v", item.ItemID, got)
		}
	}
}

// A turn started for the person's own message, while the goal holds the
// conversation's woken work, claims only that message: the woken items stay
// queued. A claim over that same message without the scope is refused, because
// it would leave queued work behind without saying so.
func TestStartClaimTakesOnlyThePersonsInputWhenScoped(t *testing.T) {
	ctx := context.Background()
	s, target, woken, person := scopeFixture(t)
	pending, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(pending) != 3 {
		t.Fatalf("pending %d (%v), want 3", len(pending), err)
	}
	direct := seam.InboxScopeDirectOperator.InScope(pending)
	if len(direct) != 1 || direct[0].ItemID != person.ItemID {
		t.Fatalf("direct input %+v, want only the person's message", direct)
	}
	if err = s.claimInboxStart(ctx, claimCommand(target, direct), seam.NewOpaqueID()); err == nil {
		t.Fatal("an unscoped claim over part of the queue was accepted")
	}
	cmd := claimCommand(target, direct)
	cmd.InboxScope = seam.InboxScopeDirectOperator
	op := seam.NewOpaqueID()
	if err = s.claimInboxStart(ctx, cmd, op); err != nil {
		t.Fatalf("scoped claim of the person's message: %v", err)
	}
	if got, ok := s.ReadInboxItem(person.ItemID); !ok || got.OperationID != op {
		t.Fatalf("the person's message was not claimed: %+v", got)
	}
	assertStillPending(t, s, woken)
}

// A running turn's tool round in a held conversation takes only the person's
// own input; the woken items stay queued for when the goal can run again.
func TestToolRoundTakesOnlyThePersonsInputWhenScoped(t *testing.T) {
	ctx := context.Background()
	s, target, woken, person := scopeFixture(t)
	batch, err := s.PrepareInboxTurnScoped(ctx, seam.LiveControlTarget{OperationID: seam.NewOpaqueID(), Conversation: target}, 0, seam.InboxScopeDirectOperator)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Items) != 1 || batch.Items[0].ItemID != person.ItemID {
		t.Fatalf("tool round took %+v, want only the person's message", batch.Items)
	}
	assertStillPending(t, s, woken)
}
