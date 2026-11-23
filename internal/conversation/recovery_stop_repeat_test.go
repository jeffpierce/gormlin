package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A second stop of the same attempt is a success: the first interrupt may not
// have been confirmed, so the interrupt is reserved again and sent again rather
// than refused with "an interrupt is already reserved; reconcile".
func TestRepeatRecoveryStopResendsInterruptAndSucceeds(t *testing.T) {
	s, target, _ := rehomeFixture(t)
	head, err := readHead(context.Background(), string(target.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	attemptID := seam.NewOpaqueID()
	session := seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "turn"}
	f := s.flight()
	f.mu.Lock()
	f.stops = map[seam.OpaqueID]*seam.RecoveryStopIntent{}
	f.attempts = map[seam.OpaqueID]*seam.SavedProviderAttempt{attemptID: {State: "pending", ConversationID: target.ConversationID,
		AcceptedHead: seam.OpaqueID(head.HeadID), Session: session, Decision: seam.ContinuationDecision{CredentialSource: "source"}}}
	f.mu.Unlock()
	begin := func() seam.RecoveryStopIntent {
		intent, err := s.BeginRecoveryStop(context.Background(), seam.RecoveryStopIntent{OperationID: seam.NewOpaqueID(), CreatedAt: time.Now(),
			Request: seam.RecoveryStopRequest{CommandID: seam.NewOpaqueID(), ConversationID: target.ConversationID, AttemptOperationID: attemptID,
				HeadID: seam.OpaqueID(head.HeadID), Generation: int(head.Generation)},
			Session: session, CredentialSource: "source"})
		if err != nil {
			t.Fatalf("begin stop: %v", err)
		}
		return intent
	}
	first, second := begin(), begin()
	if err := s.ReserveRecoveryInterrupt(context.Background(), first.Request.CommandID); err != nil {
		t.Fatalf("first interrupt reservation: %v", err)
	}
	if err := s.ReserveRecoveryInterrupt(context.Background(), second.Request.CommandID); err != nil {
		t.Fatalf("a repeat stop of the same attempt was refused: %v", err)
	}
	if err := s.ReserveRecoveryInterrupt(context.Background(), first.Request.CommandID); err != nil {
		t.Fatalf("pressing the same stop again was refused: %v", err)
	}
}
