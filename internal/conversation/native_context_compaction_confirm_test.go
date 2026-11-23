package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Confirming a native compaction retains a checkpoint the context panel reads from the conversation's activity push,
// so the confirm must push it (after live.mu is released).
func TestConfirmNativeCompactionPushesActivity(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	op := seam.NewOpaqueID()
	journal.mu.Lock()
	journal.intents[string(op)] = &dispatchIntent{OperationID: string(op), ConversationID: string(from.ConversationID),
		ExpectedHeadID: string(from.HeadID), ExpectedGeneration: int64(from.Generation), CommandJSON: "{}", State: "running", Active: true,
		Accepted: seam.Accepted{State: seam.AcceptanceAccepted, ConversationID: from.ConversationID,
			Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: op}, ReceiptID: seam.NewOpaqueID(), MessageID: seam.NewOpaqueID()},
		Origin: seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID,
			Endpoint: seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID()}}}}
	journal.mu.Unlock()
	t.Cleanup(func() {
		journal.mu.Lock()
		delete(journal.intents, string(op))
		journal.mu.Unlock()
		live.mu.Lock()
		delete(live.compactions, op)
		live.mu.Unlock()
	})
	target := seam.ContextCheckpointTarget{ConversationID: from.ConversationID, HeadID: from.HeadID, Generation: from.Generation, OperationID: op}
	decision := seam.ContinuationDecision{Session: &seam.ProviderSession{}}
	intent := seam.NativeContextCompactionIntent{Target: target, Decision: decision, ReservedCheckpointID: seam.NewOpaqueID(), CreatedAt: time.Now().UTC()}
	if err := s.BeginNativeContextCompaction(ctx, intent); err != nil {
		t.Fatal(err)
	}
	probe := &statePushProbe{}
	s.SetStateChangeSink(probe)

	expectPush(t, probe, "a confirmed native compaction", seam.StateTopicConversationActivity, string(from.ConversationID), func() {
		if _, err := s.ConfirmNativeContextCompaction(ctx, target, decision, seam.NativeContextCompactionObservation{}); err != nil {
			t.Fatal(err)
		}
	})
}
