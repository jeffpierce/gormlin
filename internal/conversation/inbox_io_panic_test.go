package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestClaimIOPanicReleasesAndWritesAbort(t *testing.T) {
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
	// The claim whose write panicked is released in memory at once; the
	// background writer writes its abort line without reading back the one
	// that may have landed before the panic, so the line may be there twice.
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
	if count == 0 {
		t.Fatal("abort line missing")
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

// A panicked rehome write is a failed write: the move is dropped so the next
// one runs, and the panic comes back to the caller as the failure it was.
func TestRehomeIOPanicIsFailedWriteAndRetryRuns(t *testing.T) {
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
	r.rehome = a
	if f.rehomeAttempts == nil {
		f.rehomeAttempts = make(map[seam.OpaqueID]*inboxRehomeAttempt)
	}
	f.rehomeAttempts[item.ItemID] = a
	marker := &struct{ label string }{"rehome panic"}
	var observed any
	writeErr := func() error {
		defer func() { observed = recover() }()
		return inboxRehomeIO(f, a, func() error {
			if err := s.appendQueueLog(rehomed, r.replay); err != nil {
				return err
			}
			panic(marker)
		})
	}()
	if observed != nil {
		f.mu.Unlock()
		t.Fatalf("a panicked rehome write escaped: %v", observed)
	}
	if writeErr == nil || !strings.Contains(writeErr.Error(), "rehome panic") || a.ioBusy {
		f.mu.Unlock()
		t.Fatalf("panicked write: err=%v busy=%v", writeErr, a.ioBusy)
	}
	if r.rehome != nil || f.rehomeAttempts[item.ItemID] != nil {
		f.mu.Unlock()
		t.Fatal("a panicked write left its move in place")
	}
	f.mu.Unlock()
	if !f.mu.TryLock() {
		t.Fatal("flight lock remained held after panic")
	}
	f.mu.Unlock()
	if moved, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); err != nil || moved != 1 {
		t.Fatalf("retry after a panicked write: moved=%d err=%v", moved, err)
	}
	got, ok := s.ReadInboxItem(item.ItemID)
	if !ok || got.ConversationID != to.ConversationID || got.State != "pending" {
		t.Fatalf("move status: %+v", got)
	}
}
