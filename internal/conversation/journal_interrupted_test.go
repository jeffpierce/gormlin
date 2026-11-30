package conversation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type fakeActivityReader struct {
	active bool
	err    error
	calls  int
}

func (r *fakeActivityReader) IsOperationActive(context.Context, seam.OpaqueID) (bool, error) {
	r.calls++
	return r.active, r.err
}

func seedActiveIntent(t *testing.T, conversation seam.OpaqueID) string {
	t.Helper()
	op := string(seam.NewOpaqueID())
	if err := admitDispatchIntent(dispatchIntent{OperationID: op, CommandID: string(seam.NewOpaqueID()), ConversationID: string(conversation),
		State: "started", Active: true, AcceptedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, op); journal.mu.Unlock() })
	return op
}

// An earlier operation that is still marked active after its owner is gone is
// settled in memory and the send goes ahead: no polling, no "try again in a
// moment" refusal.
func TestSendAfterInterruptedOperationDispatchesAtOnce(t *testing.T) {
	s, target, items := claimFixture(t)
	reader := &fakeActivityReader{}
	s.dispatchActivityReader = reader
	earlier := seedActiveIntent(t, target.ConversationID)
	cmd := claimCommand(target, items)
	t.Cleanup(func() {
		pendingCommands.Lock()
		delete(pendingCommands.entries, cmd.CommandID)
		pendingCommands.Unlock()
	})
	op := seam.NewOpaqueID()
	syncs := timeTranscriptSyncs(t)
	before := syncs.read()
	started := time.Now()
	err := s.BeginDispatch(context.Background(), cmd, seam.Accepted{Envelope: seam.Envelope{OperationID: op, ConfigRevision: seam.ConfigRevisionInt(1)}})
	elapsed := time.Since(started)
	durable := syncs.since(before)
	if err != nil && (strings.Contains(err.Error(), "reconcil") || strings.Contains(err.Error(), "try again in a moment")) {
		t.Fatalf("send was refused for the interrupted operation: %v", err)
	}
	// The send's own admission appends (claims, the accepted frame, their
	// settlement) are synced before BeginDispatch returns, and that is meant:
	// the send is durable when admitted. Their fsyncs are the disk's time, not
	// a wait for the earlier operation, so they are taken out of the bound;
	// everything else (asking the registry, settling in memory, the appends'
	// writes and locks) stays in it.
	waited := elapsed - durable.total
	t.Logf("BeginDispatch took %v: %v in %d transcript fsyncs, %v everything else", elapsed, durable.total, durable.count, waited)
	if waited >= 90*time.Millisecond {
		t.Fatalf("send waited %v for the interrupted operation (%v in total, %v of it in %d fsyncs of its own appends)", waited, elapsed, durable.total, durable.count)
	}
	if in, ok := dispatchIntentFor(earlier); !ok || in.Active || in.State != string(seam.OutcomeInterrupted) {
		t.Fatalf("interrupted operation was not settled in memory: %+v", in)
	}
	if reader.calls != 1 {
		t.Fatalf("activity reader asked %d times, want once", reader.calls)
	}
	t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, string(op)); journal.mu.Unlock() })
}

// When the host registry cannot be asked, the send fails once with that cause. It
// does not poll for two seconds and then report "interrupted settlement pending".
func TestSendWithUnobservableEarlierOperationFailsOnceWithItsCause(t *testing.T) {
	s, target, items := claimFixture(t)
	failure := errors.New("message authority is closing")
	s.dispatchActivityReader = &fakeActivityReader{err: failure}
	seedActiveIntent(t, target.ConversationID)
	cmd := claimCommand(target, items)
	t.Cleanup(func() {
		pendingCommands.Lock()
		delete(pendingCommands.entries, cmd.CommandID)
		pendingCommands.Unlock()
	})
	started := time.Now()
	err := s.BeginDispatch(context.Background(), cmd, seam.Accepted{Envelope: seam.Envelope{OperationID: seam.NewOpaqueID(), ConfigRevision: seam.ConfigRevisionInt(1)}})
	if err == nil || !errors.Is(err, failure) {
		t.Fatalf("send did not fail with the registry's cause: %v", err)
	}
	if strings.Contains(err.Error(), "interrupted_settlement_pending") || time.Since(started) >= 90*time.Millisecond {
		t.Fatalf("send polled or used the removed refusal: %v after %v", err, time.Since(started))
	}
}
