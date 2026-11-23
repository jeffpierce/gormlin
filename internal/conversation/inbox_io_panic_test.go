package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestClaimIOPanicRetainsUnknownAfterWrite(t *testing.T) {
	ctx := context.Background()
	s, target, items := claimFixture(t)
	f := s.flight()
	scope, flush := stateNotificationScope(ctx)
	f.mu.Lock()
	a, err := s.beginInboxClaimLocked(scope, f, items, seam.NewOpaqueID(), "next_turn", 0)
	if err != nil {
		f.mu.Unlock()
		flush()
		t.Fatal(err)
	}
	a.aborting = true
	marker := &struct{ label string }{"claim panic"}
	var observed any
	func() {
		defer func() { observed = recover() }()
		_ = inboxClaimIO(scope, f, a, func() error {
			if err := s.transcriptFiles.AppendFact(ctx, string(target.ConversationID), a.steps[0].name, a.steps[0].abort); err != nil {
				return err
			}
			panic(marker)
		})
	}()
	if observed != marker || !a.ioPanic || a.ioBusy || f.inbox[items[0].ItemID].claim != a {
		f.mu.Unlock()
		flush()
		t.Fatal("panic or claim ownership was lost")
	}
	f.mu.Unlock()
	flush()
	if !f.mu.TryLock() {
		t.Fatal("flight lock remained held after panic")
	}
	f.mu.Unlock()
	// The claim whose write panicked is released in memory at once; whether the
	// abort line landed is read back from the transcript in the background.
	if claimErr := s.RecoverInbox(ctx, target.ConversationID, nil); claimErr != nil {
		t.Fatalf("recovery refused after a panicked claim write: %v", claimErr)
	}
	claimSettleWG.Wait()
	got, ok := s.ReadInboxItem(items[0].ItemID)
	if !ok || got.Cause != "" || got.State != "pending" {
		t.Fatalf("claim status: %+v", got)
	}
	rows, err := s.strictInboxClaimHistory(ctx, target.ConversationID, goalWakeFactName)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, raw := range rows {
		var v goalWakeFact
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		if v.ClaimID == a.id && v.Phase == "claim_aborted" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("abort writes=%d", count)
	}
}

func TestClaimPanicInvalidationPreservesOriginalAndFinalizers(t *testing.T) {
	s, target, items := claimFixture(t)
	f := s.flight()
	old := stateSink.Load()
	defer stateSink.Store(old)
	marker := &struct{ label string }{"original I/O panic"}
	var noticed, unlocked, finalized bool
	var observed any
	func() {
		defer func() { observed = recover() }()
		ctx, outer := stateNotificationScope(context.Background())
		defer outer()
		finishAfterStateNotifications(ctx, func() { finalized = true })
		ctx, inner := stateNotificationScope(ctx)
		defer inner()
		f.mu.Lock()
		defer f.mu.Unlock()
		a, err := s.beginInboxClaimLocked(ctx, f, items, seam.NewOpaqueID(), "next_turn", 0)
		if err != nil {
			t.Fatal(err)
		}
		s.SetStateChangeSink(claimPanicSink{changed: func(topic seam.StateTopic) {
			if topic != seam.StateTopicConversationInbox {
				return
			}
			noticed = true
			unlocked = f.mu.TryLock()
			if unlocked {
				f.mu.Unlock()
			}
			panic("notification panic")
		}})
		_ = inboxClaimIO(ctx, f, a, func() error { panic(marker) })
	}()
	if observed != marker || !noticed || !unlocked || !finalized {
		t.Fatalf("panic=%v noticed=%v unlocked=%v finalized=%v", observed, noticed, unlocked, finalized)
	}
	got, ok := s.ReadInboxItem(items[0].ItemID)
	if !ok || got.Cause != "" || got.ConversationID != target.ConversationID {
		t.Fatalf("claim status: %+v", got)
	}
}

type claimPanicSink struct{ changed func(seam.StateTopic) }

func (s claimPanicSink) Changed(topic seam.StateTopic, _ string, _ int64) { s.changed(topic) }

func TestRehomeIOPanicRetainsUnknownAfterWrite(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	item, err := s.SubmitInbox(ctx, localGateCommand(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	f := s.flight()
	f.mu.Lock()
	r := f.inbox[item.ItemID]
	rehomed := r.item
	rehomed.ConversationID = to.ConversationID
	a := &inboxRehomeAttempt{from: from.ConversationID, to: to.ConversationID, item: rehomed, phase: "queue"}
	a.snapshot, err = snapshotInboxRehome(f, r)
	if err != nil {
		f.mu.Unlock()
		t.Fatal(err)
	}
	r.rehome = a
	if f.rehomeAttempts == nil {
		f.rehomeAttempts = make(map[seam.OpaqueID]*inboxRehomeAttempt)
	}
	f.rehomeAttempts[item.ItemID] = a
	marker := &struct{ label string }{"rehome panic"}
	var observed any
	func() {
		defer func() { observed = recover() }()
		_ = inboxRehomeIO(f, a, func() error {
			if err := appendInboxQueuedContext(ctx, s.transcriptFiles, rehomed); err != nil {
				return err
			}
			panic(marker)
		})
	}()
	if observed != marker || !a.ioPanic || a.ioBusy || f.rehomeAttempts[item.ItemID] != a {
		f.mu.Unlock()
		t.Fatal("panic or rehome ownership was lost")
	}
	f.mu.Unlock()
	if !f.mu.TryLock() {
		t.Fatal("flight lock remained held after panic")
	}
	f.mu.Unlock()
	_, moveErr := s.MovePendingInbox(from.ConversationID, to.ConversationID)
	var moveTyped seam.TypedError
	if !errors.As(moveErr, &moveTyped) || moveTyped.UnderlyingCause.Type != "inbox_rehome_io_unknown" {
		t.Fatalf("unknown move: %v", moveErr)
	}
	got, ok := s.ReadInboxItem(item.ItemID)
	if !ok || got.Cause != "rollover_io_unknown" || got.ConversationID != from.ConversationID {
		t.Fatalf("move status: %+v", got)
	}
	files := s.transcriptFiles
	unlockConv1 := files.lockConv(string(to.ConversationID), "test")
	state, _, _, err := files.state(string(to.ConversationID))
	if err != nil {
		unlockConv1()
		t.Fatal(err)
	}
	count := 0
	for _, line := range state.ordered {
		if line.Fact == factInboxQueue {
			count++
		}
	}
	unlockConv1()
	if count != 1 {
		t.Fatalf("destination queue writes=%d", count)
	}
}
