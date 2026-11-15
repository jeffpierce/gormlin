package conversation

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal wake must not be visible to the inbox pump or frame readers before
// its binding succeeds; a refused binding must leave neither behind.
func TestGoalWakeBindingPrecedesPublication(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coordinate, err := createRootWithTitleSource(ctx, "goal-agent", "Goal", "manual")
	if err != nil {
		t.Fatal(err)
	}
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: coordinate.StandingAgentID, ConversationID: coordinate.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: "goal", CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		Source: coordinate, Destination: coordinate, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"),
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	checkInvisible := func(w seam.WakeAdmission) {
		t.Helper()
		if _, found := s.ReadInboxItem(w.WorkOriginID); found {
			t.Fatal("unbound wake was visible to the inbox")
		}
		if _, found := journalFrameFor(w.OperationID, "work.queued"); found {
			t.Fatal("unbound wake frame was visible")
		}
	}
	refused := errors.New("binding refused")
	failed, err := s.AdmitWake(ctx, producer, cmd, func(_ context.Context, w seam.WakeAdmission) error { checkInvisible(w); return refused })
	if !errors.Is(err, refused) {
		t.Fatalf("binding failure = %v", err)
	}
	checkInvisible(failed)
	if _, err := s.ReadWakeAdmission(ctx, producer, failed.WorkOriginID); err == nil {
		t.Fatal("refused wake has a readable receipt")
	}
	callCtx, cancel := context.WithCancel(ctx)
	type result struct {
		wake seam.WakeAdmission
		err  error
	}
	entered, release, resultCh := make(chan seam.WakeAdmission, 1), make(chan struct{}), make(chan result, 1)
	go func() {
		wake, err := s.AdmitWake(callCtx, producer, cmd, func(_ context.Context, w seam.WakeAdmission) error {
			entered <- w
			<-release
			cancel()
			return nil
		})
		resultCh <- result{wake, err}
	}()
	staged := <-entered
	checkInvisible(staged)
	if items, _, err := s.pendingInbox(ctx, coordinate.ConversationID, false); err != nil || len(items) != 0 {
		t.Fatalf("inbox pump saw staged wake: %+v, %v", items, err)
	}
	close(release)
	committed := <-resultCh
	wake, err := committed.wake, committed.err
	if err != nil {
		t.Fatalf("saved binding did not publish after cancellation: %v", err)
	}
	item, found := s.ReadInboxItem(wake.WorkOriginID)
	if !found || item.State != "pending" || item.Origin != "goal" {
		t.Fatalf("published inbox = %+v found=%v", item, found)
	}
	if _, found := journalFrameFor(wake.OperationID, "work.queued"); !found {
		t.Fatal("committed wake frame missing")
	}
	replayed, err := s.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error { t.Fatal("replay reran binding"); return nil })
	if err != nil || replayed.WorkOriginID != wake.WorkOriginID || replayed.ReceiptID != wake.ReceiptID {
		t.Fatalf("replay = %+v, %v", replayed, err)
	}
	cmd.Input = seam.TextContent("different")
	if _, err = s.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error { return nil }); err == nil {
		t.Fatal("changed replay accepted")
	}
	if _, err = s.AdmitInboxWake(ctx, producer, cmd); err == nil {
		t.Fatal("goal wake bypassed its binding hook")
	}

	// A real rollover commit must wait for the binding and then move its
	// published pending item. Once committed, a new old-target wake must
	// refuse before binding and let the goal owner resolve the successor.
	rollID := seam.NewOpaqueID()
	start := seam.ContextRolloverStart{CommandID: rollID, ExpectedHeadID: coordinate.HeadID, ExpectedGeneration: coordinate.Generation}
	view := seam.ContextRollover{CommandID: rollID, Phase: "handoff_ready", Predecessor: coordinate, Bootstrap: "handoff"}
	hub.mu.Lock()
	hub.rollovers[rollID] = &rolloverRecord{view: view, start: start}
	hub.rolloverOrder = append(hub.rolloverOrder, rollID)
	hub.mu.Unlock()
	cmd.CommandID = seam.NewOpaqueID()
	entered = make(chan seam.WakeAdmission, 1)
	release = make(chan struct{})
	resultCh = make(chan result, 1)
	go func() {
		w, e := s.AdmitWake(ctx, producer, cmd, func(_ context.Context, w seam.WakeAdmission) error { entered <- w; <-release; return nil })
		resultCh <- result{w, e}
	}()
	<-entered
	type rolloverResult struct {
		view seam.ContextRollover
		err  error
	}
	rollCh := make(chan rolloverResult, 1)
	go func() { v, e := s.CommitContextRollover(ctx, rollID); rollCh <- rolloverResult{v, e} }()
	select {
	case premature := <-rollCh:
		t.Fatalf("rollover passed in-flight binding: %+v", premature)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	published := <-resultCh
	if published.err != nil {
		t.Fatal(published.err)
	}
	rolled := <-rollCh
	if rolled.err != nil || rolled.view.Successor == nil {
		t.Fatalf("rollover = %+v, %v", rolled.view, rolled.err)
	}
	moved, found := s.ReadInboxItem(published.wake.WorkOriginID)
	if !found || moved.ConversationID != rolled.view.Successor.ConversationID {
		t.Fatalf("wake not moved to exact successor: %+v", moved)
	}
	replayed, err = s.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error { t.Fatal("replay rebound after rollover"); return nil })
	if err != nil || replayed.WorkOriginID != published.wake.WorkOriginID {
		t.Fatalf("replay after rollover = %+v, %v", replayed, err)
	}
	cmd.CommandID = seam.NewOpaqueID()
	if _, err = s.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error {
		t.Fatal("old target bound after rollover")
		return nil
	}); err == nil {
		t.Fatal("new old-target wake accepted after rollover")
	}
}
