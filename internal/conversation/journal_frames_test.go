package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A continuing operation can append frames after a restart, when this process
// has no admitted dispatch for it. The frame store keys the frame by operation
// and event alone, so the write must not be refused for the missing intent.
func TestAppendFrameStoresAFrameWithoutAnAdmittedDispatch(t *testing.T) {
	conversation := seam.OpaqueID(seam.NewOpaqueID())
	operation := seam.NewOpaqueID()
	event := "frame-without-intent"
	frame := seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: conversation},
		OperationID: operation, EventKey: event, SchemaVersion: seam.SchemaStreamEvent, Payload: []byte(`{}`)}
	t.Cleanup(func() {
		frameStore.mu.Lock()
		delete(frameStore.byKey, workFrameKey{operation: operation, event: event})
		delete(frameStore.byID, string(conversation))
		frameStore.mu.Unlock()
	})
	if _, ok := dispatchIntentFor(string(operation)); ok {
		t.Fatal("test precondition: the operation has an admitted dispatch")
	}

	stored, err := appendFrame(context.Background(), frame)
	if err != nil {
		t.Fatalf("append frame without a dispatch: %v", err)
	}
	if stored.OperationID != operation || stored.EventKey != event || stored.ConversationSequence == 0 {
		t.Fatalf("stored frame lost its identity: %+v", stored)
	}
	replayed, err := appendFrame(context.Background(), frame)
	if err != nil || replayed.FrameID != stored.FrameID || replayed.ConversationSequence != stored.ConversationSequence {
		t.Fatalf("same operation and event key did not replay the stored frame: %+v, %v", replayed, err)
	}
}
