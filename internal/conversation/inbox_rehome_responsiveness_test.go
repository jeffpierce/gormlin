package conversation

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func rehomeOrdinaryWake(t *testing.T, s *Store, target seam.ConversationCoordinate) (*WorkProducer, seam.WakeAdmission) {
	t.Helper()
	ctx := context.Background()
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wake, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{InboxOrigin: "wake", CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: target, Destination: target,
		ExpectedConfigRevision: 1, Input: seam.TextContent("unrelated"), Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}})
	if err != nil {
		t.Fatal(err)
	}
	return producer, wake
}

func waitRehomeIO(t *testing.T, s *Store, id seam.OpaqueID) {
	t.Helper()
	waitClaimCondition(t, func() bool {
		f := s.flight()
		f.mu.Lock()
		defer f.mu.Unlock()
		a := f.rehomeAttempts[id]
		return a != nil && a.ioBusy
	})
}

// waitRehomeAppendParked waits until the rehome goroutine that test started is
// inside the transcript append and parked on a conversation lock the test
// holds. ioBusy alone is set before AppendFact checks its context, so a cancel
// sent then can stop the write before it starts; once the goroutine is in
// appendLineLocked the context check is behind it and the write will land.
func waitRehomeAppendParked(t *testing.T) {
	t.Helper()
	creator := "created by github.com/jeffpierce/gormlin/internal/conversation." + t.Name()
	deadline := time.Now().Add(5 * time.Second)
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(g, creator) && strings.Contains(g, "(*TranscriptFiles).appendLineLocked") &&
				strings.Contains(g, "sync.Mutex.Lock") {
				return
			}
		}
		if n == len(buf) {
			buf = make([]byte, 2*len(buf))
			continue
		}
		if time.Now().After(deadline) {
			t.Fatal("rehome append never parked on the held conversation lock")
		}
		runtime.Gosched()
	}
}

func TestBlockedRehomeIOAllowsUnrelatedStopAndReentry(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	third, err := createRootWithTitleSource(ctx, "other-agent", "Other", "manual")
	if err != nil {
		t.Fatal(err)
	}
	producer, wake := rehomeOrdinaryWake(t, s, third)
	cmd := localGateCommand(from.ConversationID)
	item, err := s.SubmitInbox(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	sink := &localReentrantSink{store: s}
	s.SetStateChangeSink(sink)
	files := s.transcriptFiles
	unlockConv1 := files.lockConv(string(to.ConversationID), "test")
	done := make(chan error, 1)
	go func() { _, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); done <- err }()
	waitRehomeIO(t, s, item.ItemID)
	got, ok := s.ReadInboxItem(item.ItemID)
	if !ok || got.Cause != "rollover_settlement_pending" {
		unlockConv1()
		t.Fatalf("pending item: %+v", got)
	}
	if _, err := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: cmd.AttachmentCoordinate, ItemID: item.ItemID, ExpectedRevision: item.Revision, Content: seam.TextContent("changed")}, false); err == nil {
		unlockConv1()
		t.Fatal("edit crossed rehome")
	}
	if _, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); err == nil {
		unlockConv1()
		t.Fatal("second mover crossed the batch owner")
	}
	stop := make(chan error, 1)
	go func() {
		reply, err := s.StopWake(ctx, producer, seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: wake.WorkOriginID, ProducerRevision: 1})
		if err == nil && reply.Disposition != "stopped" {
			err = inboxRehomePending()
		}
		stop <- err
	}()
	select {
	case err := <-stop:
		if err != nil {
			unlockConv1()
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		unlockConv1()
		t.Fatal("unrelated Stop blocked on rehome disk I/O")
	}
	unlockConv1()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("rehome or notification reentry stuck")
	}
	got, ok = s.ReadInboxItem(item.ItemID)
	if !ok || got.ConversationID != to.ConversationID || got.Cause != "" {
		t.Fatalf("moved item: %+v", got)
	}
}

func TestBlockedWakeRehomeKeepsCursorAndStopResponsive(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	wake := rehomeWake(t, s, from)
	rehomeWake(t, s, to)
	page, err := s.ReadPendingWakes(ctx, to.StandingAgentID, to.ConversationID, 0, 10)
	if err != nil || len(page.Wakes) != 1 {
		t.Fatalf("initial page: %+v %v", page, err)
	}
	third, err := createRootWithTitleSource(ctx, "other-agent", "Other", "manual")
	if err != nil {
		t.Fatal(err)
	}
	producer, otherWake := rehomeOrdinaryWake(t, s, third)
	f := s.flight()
	f.wakeSequenceMu.Lock()
	done := make(chan error, 1)
	go func() { _, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); done <- err }()
	waitRehomeIO(t, s, wake.WorkOriginID)
	if _, err := s.ReadPendingWakes(ctx, to.StandingAgentID, to.ConversationID, page.ThroughSequence, 10, seam.WakeVisibilityCursorVersion); err == nil {
		f.wakeSequenceMu.Unlock()
		t.Fatal("cursor advanced across unresolved wake")
	}
	stop := make(chan error, 1)
	go func() {
		_, err := s.StopWake(ctx, producer, seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: otherWake.WorkOriginID, ProducerRevision: 1})
		stop <- err
	}()
	select {
	case err := <-stop:
		if err != nil {
			f.wakeSequenceMu.Unlock()
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		f.wakeSequenceMu.Unlock()
		t.Fatal("other Stop blocked on sequence allocation")
	}
	f.wakeSequenceMu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wake rehome stuck")
	}
	after, err := s.ReadPendingWakes(ctx, to.StandingAgentID, to.ConversationID, page.ThroughSequence, 10, seam.WakeVisibilityCursorVersion)
	if err != nil || len(after.Wakes) != 1 || after.Wakes[0].Admission.WorkOriginID != wake.WorkOriginID || after.Wakes[0].QueueSequence <= page.ThroughSequence {
		t.Fatalf("cursor after move: %+v %v", after, err)
	}
}

func TestRehomeHoldsChangedHostIdentityAndReconciles(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	cmd := localGateCommand(from.ConversationID)
	item, err := s.SubmitInbox(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	files := s.transcriptFiles
	unlockConv2 := files.lockConv(string(to.ConversationID), "test")
	done := make(chan error, 1)
	go func() { _, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); done <- err }()
	waitRehomeIO(t, s, item.ItemID)
	f := s.flight()
	f.mu.Lock()
	r := f.inbox[item.ItemID]
	original := r.principal
	r.principal = "different"
	f.mu.Unlock()
	unlockConv2()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("changed host identity was accepted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("rehome stuck")
	}
	f.mu.Lock()
	a := f.rehomeAttempts[item.ItemID]
	if a == nil || a.phase != "settle" {
		f.mu.Unlock()
		t.Fatalf("queue evidence not retained: %+v", a)
	}
	r.principal = original
	f.mu.Unlock()
	if _, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); err != nil {
		t.Fatal(err)
	}
	got, ok := s.ReadInboxItem(item.ItemID)
	if !ok || got.ConversationID != to.ConversationID || got.ItemID != item.ItemID {
		t.Fatalf("retry: %+v", got)
	}
	unlockConv3 := files.lockConv(string(to.ConversationID), "test")
	state, _, _, err := files.state(string(to.ConversationID))
	if err != nil {
		unlockConv3()
		t.Fatal(err)
	}
	count := 0
	for _, line := range state.ordered {
		if line.Fact == factInboxQueue {
			count++
		}
	}
	unlockConv3()
	if count != 1 {
		t.Fatalf("destination queue facts=%d", count)
	}
}

// rehomeJoinBound is how long a test's cleanup waits for its rehome worker to
// finish once it is cancelled and its lock released.
var rehomeJoinBound = 10 * time.Second

func TestCancelledRehomeRetainsExactQueuedFact(t *testing.T) {
	s, from, to := rehomeFixture(t)
	cmd := localGateCommand(from.ConversationID)
	cmd.InterruptOperationID = seam.NewOpaqueID()
	item, err := s.SubmitInbox(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	files := s.transcriptFiles
	var unlockOnce sync.Once
	heldConv4 := files.lockConv(string(to.ConversationID), "test")
	unlockConv4 := func() { unlockOnce.Do(heldConv4) }
	done := make(chan error, 1)
	finished := make(chan struct{})
	// Registered before any wait, so it runs ahead of the fixture's teardown
	// even when a watchdog below fails the test while the lock is still held:
	// the rehome is cancelled, the lock let go once, and the worker joined
	// before the shared fixture state is reset and the directory removed.
	t.Cleanup(func() {
		cancel()
		unlockConv4()
		select {
		case <-finished:
		case <-time.After(rehomeJoinBound):
			leaveRehomeFixture(t, "the rehome worker did not finish after its cancel and the lock's release")
		}
	})
	go func() {
		defer close(finished)
		_, err := s.movePendingInbox(ctx, from.ConversationID, to.ConversationID)
		done <- err
	}()
	waitRehomeIO(t, s, item.ItemID)
	// Cancel only once the destination write is committed to landing; the
	// settle step then sees the cancel and the queued fact must be retained.
	waitRehomeAppendParked(t)
	cancel()
	unlockConv4()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel result: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled rehome stuck")
	}
	f := s.flight()
	f.mu.Lock()
	a := f.rehomeAttempts[item.ItemID]
	if a == nil || a.phase != "settle" {
		f.mu.Unlock()
		t.Fatalf("queued attempt: %+v", a)
	}
	f.mu.Unlock()
	if _, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); err != nil {
		t.Fatal(err)
	}
	got, ok := s.ReadInboxItem(item.ItemID)
	if !ok || got.ConversationID != to.ConversationID || got.InterruptOperationID != item.InterruptOperationID {
		t.Fatalf("retried item: %+v", got)
	}
	unlockConv5 := files.lockConv(string(to.ConversationID), "test")
	state, _, _, err := files.state(string(to.ConversationID))
	if err != nil {
		unlockConv5()
		t.Fatal(err)
	}
	count := 0
	for _, line := range state.ordered {
		if line.Fact == factInboxQueue {
			count++
		}
	}
	unlockConv5()
	if count != 1 {
		t.Fatalf("destination queue writes=%d", count)
	}
}
