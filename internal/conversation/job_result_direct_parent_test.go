package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReadJobResultParentOperationStatusRequiresExactLifecycleEvidence(t *testing.T) {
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
	active, err := store.ReadJobResultParentOperationStatus(ctx, operation)
	if err != nil || active.State != seam.JobResultParentActive || active.EvidenceSource != "active_dispatch_intent" {
		t.Fatalf("active parent status=%+v err=%v", active, err)
	}
	if err := settleDispatchIntent(ctx, string(operation), string(seam.OutcomeCompleted)); err != nil {
		t.Fatal(err)
	}
	ended, err := store.ReadJobResultParentOperationStatus(ctx, operation)
	if err != nil || ended.State != seam.JobResultParentEnded || ended.EvidenceSource != "operation_terminal_result" {
		t.Fatalf("ended parent status=%+v err=%v", ended, err)
	}
}
