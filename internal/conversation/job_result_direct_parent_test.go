package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkerDispatchIsActiveOnlyUntilSettlement(t *testing.T) {
	ctx := context.Background()
	operation, command := seam.NewOpaqueID(), seam.NewOpaqueID()
	if err := admitDispatchIntent(dispatchIntent{OperationID: string(operation), CommandID: string(command),
		ConversationID: "parent", State: "accepted", Active: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		journal.mu.Lock()
		delete(journal.intents, string(operation))
		journal.mu.Unlock()
	})

	store := &Store{}
	if !store.HasActiveDispatch(operation) {
		t.Fatal("active dispatch missing")
	}
	if err := settleDispatchIntent(ctx, string(operation), string(seam.OutcomeCompleted)); err != nil {
		t.Fatal(err)
	}
	if store.HasActiveDispatch(operation) {
		t.Fatal("settled dispatch still active")
	}
}
