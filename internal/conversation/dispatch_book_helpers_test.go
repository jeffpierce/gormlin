package conversation

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A release names the head and generation of the request it is releasing. The
// dispatch this process holds for that operation is the record of that same
// admission, so a differing coordinate must not stop the release; a second
// release finds the dispatch already settled and succeeds.
func TestAbandonIntentIsIdempotentAfterTheFirstRelease(t *testing.T) {
	operation := seam.NewOpaqueID()
	if err := admitDispatchIntent(dispatchIntent{OperationID: string(operation), ConversationID: "abandon-idempotent",
		ExpectedHeadID: "head-at-admission", ExpectedGeneration: 7, State: "accepted", Active: true, AcceptedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		journal.mu.Lock()
		delete(journal.intents, string(operation))
		journal.mu.Unlock()
	})

	at := time.Now().UTC()
	if err := abandonIntentAtHead(operation, "head-named-by-the-release", 99, "test_release", at); err != nil {
		t.Fatalf("first release: %v", err)
	}
	first, ok := dispatchIntentFor(string(operation))
	if !ok || first.Active || first.State != "abandoned_unobserved" || first.TerminalAt == nil {
		t.Fatalf("first release did not abandon the active dispatch: %+v", first)
	}
	if err := abandonIntentAtHead(operation, "head-named-by-the-release", 99, "test_release", at); err != nil {
		t.Fatalf("second release is not idempotent: %v", err)
	}
	second, ok := dispatchIntentFor(string(operation))
	if !ok || second.Active || second.State != "abandoned_unobserved" || !second.TerminalAt.Equal(*first.TerminalAt) {
		t.Fatalf("second release changed the settled dispatch: %+v", second)
	}
}

// A release after a restart has no in-process dispatch to move: the saved
// request is already settled here, so the release has nothing to do.
func TestAbandonIntentWithoutADispatchSucceeds(t *testing.T) {
	if err := abandonIntentAtHead(seam.NewOpaqueID(), "any-head", 0, "test_release", time.Now().UTC()); err != nil {
		t.Fatalf("release without a dispatch: %v", err)
	}
}
