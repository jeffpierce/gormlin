package managedbroker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Synthetic shared-boundary witness only: no process, provider or account.
func retentionWitness(t *testing.T) *broker {
	t.Helper()
	b := ownershipFixture()
	b.done = make(chan struct{})
	b.retention = &retentionIndex{root: filepath.Join(t.TempDir(), "index")}
	b.startLateUsageLocked()
	b.eventRouter = newEventRouter(b)
	return b
}

func witnessWait(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("synthetic owner did not finish")
	}
}

func witnessPublication(t *testing.T, b *broker) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := b.waitRetention(ctx); err != nil {
		t.Fatal(err)
	}
}

func witnessClose(t *testing.T, b *broker) {
	t.Helper()
	b.eventRouter.closeAndWait()
	close(b.eventsDone)
	b.owner.mu.Lock()
	b.beginCloseLocked()
	b.owner.mu.Unlock()
	witnessWait(t, b.done)
}

func TestRetentionWitnessLifetimeAndOriginalUsage(t *testing.T) {
	b := retentionWitness(t)
	observed := make(chan seam.OpaqueID, 2)
	writer := func(_ context.Context, attempt seam.OpaqueID, _ managedprocess.Event) error {
		observed <- attempt
		return nil
	}
	for i := 0; i < 4100; i++ {
		turn := fmt.Sprintf("turn-%d", i)
		b.owner.mu.Lock()
		p := participantFixture(t, b, Spec{Kind: "dispatch", OperationID: turn, ThreadID: "thread", RetainedUsage: &UsageRetention{
			AttemptID: seam.OpaqueID(fmt.Sprintf("attempt-%d", i)), AuthorityID: "authority", Observe: writer,
		}})
		p.turn, p.turnIssued = turn, true
		b.owner.mu.Unlock()
		b.eventRouter.enqueue(wireEvent(appserver.NotifTurnCompleted, fmt.Sprintf(`{"threadId":"thread","turn":{"id":%q,"status":"completed"}}`, turn)), false)
		witnessWait(t, p.terminal)
		b.owner.mu.Lock()
		p.finishLocked()
		b.owner.mu.Unlock()
		witnessPublication(t, b)
	}
	b.owner.mu.Lock()
	if len(b.tombstones) > retainedIdentityCache || len(b.lateOwners) != 0 || b.err != nil {
		t.Fatal("lifetime retention grew live owners or failed")
	}
	// Select a genuinely evicted record; map eviction order is unspecified.
	old := 0
	for b.tombstones[turnKey{"thread", fmt.Sprintf("turn-%d", old)}] {
		old++
	}
	next := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "thread"})
	next.turn, next.turnIssued = "successor", true
	b.owner.mu.Unlock()
	b.eventRouter.enqueue(wireEvent(appserver.NotifTokenUsage, fmt.Sprintf(`{"threadId":"thread","turnId":"turn-%d","tokenUsage":{}}`, old)), false)
	select {
	case id := <-observed:
		if id != seam.OpaqueID(fmt.Sprintf("attempt-%d", old)) {
			t.Fatal("late usage changed attempt")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("late usage was not restored from disk")
	}
	b.eventRouter.closeAndWait()
	b.drainLateUsage(false)
	b.owner.mu.Lock()
	if len(next.events) != 0 || b.latePending != 0 || b.lateErr != nil || len(observed) != 0 {
		t.Fatal("usage lost, duplicated, or crossed successor")
	}
	next.turnIssued = false // synthetic successor has no native effect to reconcile
	next.finishLocked()
	b.owner.mu.Unlock()
	root := b.retention.root
	witnessClose(t, b)
	if b.closeErr != nil {
		t.Fatal(b.closeErr)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("settled index not disposed")
	}
	t.Log("4100 turns completed; evicted identity restored original attempt; successor untouched; graceful shutdown disposed index")
}

func TestRetentionWitnessStorageStopAndFailure(t *testing.T) {
	t.Run("delayed-publication-live-stop", func(t *testing.T) {
		b := retentionWitness(t)
		b.owner.mu.Lock()
		p := participantFixture(t, b, Spec{Kind: "dispatch", OperationID: "live", ThreadID: "live"})
		p.turn, p.turnIssued = "live-turn", true
		b.retention.mu.Lock()
		b.rememberTurnLocked(turnKey{"historical", "old"})
		stopSpec := Spec{Kind: "stop", OperationID: "live", ThreadID: "live", TurnID: "live-turn"}
		if b.retentionAdmissionWaitLocked(stopSpec) || !b.retentionAdmissionWaitLocked(Spec{Kind: "stop", ThreadID: "other", TurnID: "old"}) {
			t.Fatal("Stop admission not exact")
		}
		stop := participantFixture(t, b, stopSpec)
		b.owner.mu.Unlock()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if b.waitRetention(ctx) != context.Canceled {
			t.Fatal("pending admission ignored cancellation")
		}
		b.eventRouter.enqueue(wireEvent(appserver.NotifTurnCompleted, `{"threadId":"live","turn":{"id":"live-turn","status":"interrupted"}}`), false)
		select {
		case event := <-stop.events:
			event.Release()
		case <-time.After(5 * time.Second):
			t.Fatal("live Stop blocked behind unrelated storage")
		}
		b.owner.mu.Lock()
		p.finishLocked()
		stop.finishLocked()
		b.owner.mu.Unlock()
		closed := make(chan struct{})
		go func() { b.eventRouter.closeAndWait(); close(b.eventsDone); close(closed) }()
		b.owner.mu.Lock()
		b.beginCloseLocked()
		b.owner.mu.Unlock()
		select {
		case <-b.done:
			t.Fatal("shutdown skipped pending publication")
		default:
		}
		b.retention.mu.Unlock()
		witnessWait(t, closed)
		witnessWait(t, b.done)
		if b.closeErr != nil {
			t.Fatal(b.closeErr)
		}
		t.Log("live Stop received terminal while unrelated storage blocked; admission canceled; shutdown joined publication")
	})
	t.Run("storage-failure", func(t *testing.T) {
		b := retentionWitness(t)
		root := b.retention.root
		if err := os.WriteFile(root, []byte("not a directory"), 0600); err != nil {
			t.Fatal(err)
		}
		b.owner.mu.Lock()
		b.rememberTurnLocked(turnKey{"failed", "turn"})
		b.owner.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := b.waitRetention(ctx); cause(err) != "retained_identity_storage_failed" {
			t.Fatalf("failure lost: %v", err)
		}
		witnessClose(t, b)
		if b.closeErr == nil {
			t.Fatal("storage failure reported successful shutdown")
		}
		if _, err := os.Stat(root); err != nil {
			t.Fatal("unsettled evidence removed")
		}
		t.Log("storage failure rejected publication and survived shutdown without deleting evidence")
	})
}
