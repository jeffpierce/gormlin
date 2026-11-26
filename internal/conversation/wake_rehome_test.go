package conversation

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type rehomeSink struct{ scopes []string }

func (s *rehomeSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic == seam.StateTopicConversationInbox {
		s.scopes = append(s.scopes, scope)
	}
}

func rehomeFixture(t *testing.T) (*Store, seam.ConversationCoordinate, seam.ConversationCoordinate) {
	t.Helper()
	oldFlight, oldFrames, oldSink := processFlight, frameStore, stateSink.Load()
	processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
	frameStore = &frameBook{byID: map[string][]seam.ConversationFrame{}, byKey: map[workFrameKey]seam.ConversationFrame{}}
	t.Cleanup(func() { processFlight, frameStore = oldFlight, oldFrames; stateSink.Store(oldSink) })
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The jobs store saves its active set (jobs-index/) about 100 ms after the last job change, on its own
	// goroutine. Wait for that save and close the homes before the temporary directory is removed (cleanups run
	// last-registered first, so this runs after the record writers below and before RemoveAll); otherwise the
	// save can land while RemoveAll is emptying the directory and the test fails with "directory not empty".
	t.Cleanup(func() {
		if err := h.Jobs.FlushActiveSet(5 * time.Second); err != nil {
			t.Errorf("save the jobs active set before the temporary directory is removed: %v", err)
		}
		if err := h.Close(); err != nil {
			t.Errorf("close the homes: %v", err)
		}
	})
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	from, err := createRootWithTitleSource(context.Background(), "agent", "From", "manual")
	if err != nil {
		t.Fatal(err)
	}
	to, err := createRootWithTitleSource(context.Background(), "agent", "To", "manual")
	if err != nil {
		t.Fatal(err)
	}
	// The background record writers use the transcript directory; they finish
	// before the temporary directory is removed.
	t.Cleanup(func() { claimSettleWG.Wait(); discordSettleWG.Wait() })
	return s, from, to
}

func rehomeWake(t *testing.T, s *Store, target seam.ConversationCoordinate) seam.WakeAdmission {
	t.Helper()
	ctx := context.Background()
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: "goal", CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		Source: target, Destination: target, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"),
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	wake, err := s.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return wake
}

// A failed visibility allocation must leave the item on its old conversation;
// retry must retain identity and place it after the successor's advanced cursor.
func TestWakeRehomeFailureRetryAndCursor(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	wake := rehomeWake(t, s, from)
	rehomeWake(t, s, to)
	page, err := s.ReadPendingWakes(ctx, to.StandingAgentID, to.ConversationID, 0, 10)
	if err != nil || len(page.Wakes) != 1 {
		t.Fatalf("successor page: %+v %v", page, err)
	}
	cursor := page.ThroughSequence
	good := s.transcriptFiles
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err = os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	s.transcriptFiles = &TranscriptFiles{root: blocked, open: map[string]*transcriptFileState{}}
	moved, moveErr := s.MovePendingInbox(from.ConversationID, to.ConversationID)
	s.transcriptFiles = good
	if moveErr == nil || moved != 0 {
		t.Fatalf("failed rehome: moved=%d err=%v", moved, moveErr)
	}
	item, found := s.ReadInboxItem(wake.WorkOriginID)
	if !found || item.ConversationID != from.ConversationID || item.State != "pending" {
		t.Fatalf("failed item: %+v", item)
	}
	if moved, err = s.MovePendingInbox(from.ConversationID, to.ConversationID); err != nil || moved != 1 {
		t.Fatalf("retry: moved=%d err=%v", moved, err)
	}
	if moved, err = s.MovePendingInbox(from.ConversationID, to.ConversationID); err != nil || moved != 0 {
		t.Fatalf("repeat: moved=%d err=%v", moved, err)
	}
	page, err = s.ReadPendingWakes(ctx, to.StandingAgentID, to.ConversationID, cursor, 10, seam.WakeVisibilityCursorVersion)
	if err != nil || len(page.Wakes) != 1 || page.Wakes[0].Admission.WorkOriginID != wake.WorkOriginID || page.ThroughSequence <= cursor {
		t.Fatalf("rehome after cursor: %+v %v", page, err)
	}
	if page.Wakes[0].Admission != wake {
		t.Fatalf("original receipt changed: %+v", page.Wakes[0].Admission)
	}
}

// An allocation failure on a later item must not hide earlier successful moves.
func TestWakeRehomePartialFailureNotifiesBothInboxes(t *testing.T) {
	s, from, to := rehomeFixture(t)
	a, b := rehomeWake(t, s, from), rehomeWake(t, s, from)
	sink := &rehomeSink{}
	s.SetStateChangeSink(sink)
	f := s.flight()
	f.wakeSequenceMu.Lock()
	f.wakeSeq = math.MaxInt64 - 1
	f.wakeSequenceMu.Unlock()
	moved, err := s.MovePendingInbox(from.ConversationID, to.ConversationID)
	if err == nil || !strings.Contains(err.Error(), "exhausted") || moved != 1 {
		t.Fatalf("partial rehome: moved=%d err=%v", moved, err)
	}
	first, _ := s.ReadInboxItem(a.WorkOriginID)
	second, _ := s.ReadInboxItem(b.WorkOriginID)
	if (first.ConversationID == to.ConversationID) == (second.ConversationID == to.ConversationID) {
		t.Fatalf("partial targets: %+v %+v", first, second)
	}
	seen := map[string]bool{}
	for _, scope := range sink.scopes {
		seen[scope] = true
	}
	if len(seen) != 2 || !seen[string(from.ConversationID)] || !seen[string(to.ConversationID)] {
		t.Fatalf("partial notifications: %v", sink.scopes)
	}
}

// A rollover may already be committed when its pending-item move fails.
// Retrying the same commit must finish that exact successor's move.
func TestWakeRehomeCommittedRolloverRetry(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	rollID := seam.NewOpaqueID()
	start := seam.ContextRolloverStart{CommandID: rollID, ExpectedHeadID: from.HeadID, ExpectedGeneration: from.Generation}
	view := seam.ContextRollover{CommandID: rollID, Phase: "handoff_ready", Predecessor: from, Bootstrap: "handoff"}
	hub.mu.Lock()
	hub.rollovers[rollID] = &rolloverRecord{view: view, start: start}
	hub.rolloverOrder = append(hub.rolloverOrder, rollID)
	hub.mu.Unlock()
	committed, err := s.CommitContextRollover(ctx, rollID)
	if err != nil || committed.Successor == nil {
		t.Fatalf("commit: %+v %v", committed, err)
	}
	// Construct the leftover state of a partially settled rollover through
	// ordinary wake admission; an unhooked non-goal wake can still be queued
	// on the predecessor and is rehomed by the same production owner.
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: from.StandingAgentID, ConversationID: from.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.WakeCreateCommand{InboxOrigin: "wake", CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		Source: from, Destination: from, ExpectedConfigRevision: 1, Input: seam.TextContent("pending"),
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	wake, err := s.AdmitInboxWake(ctx, producer, cmd)
	if err != nil {
		t.Fatal(err)
	}
	good := s.transcriptFiles
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err = os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	s.transcriptFiles = &TranscriptFiles{root: blocked, open: map[string]*transcriptFileState{}}
	err = s.finishRolloverLive(start, from.ConversationID, committed.Successor.ConversationID)
	s.transcriptFiles = good
	if err == nil {
		t.Fatal("failed rollover settlement was reported as successful")
	}
	item, found := s.ReadInboxItem(wake.WorkOriginID)
	if !found || item.ConversationID != from.ConversationID {
		t.Fatalf("failed settlement moved item: %+v", item)
	}
	retried, err := s.CommitContextRollover(ctx, rollID)
	if err != nil || retried.Successor == nil || *retried.Successor != *committed.Successor {
		t.Fatalf("retry: %+v %v", retried, err)
	}
	item, found = s.ReadInboxItem(wake.WorkOriginID)
	if !found || item.ConversationID != committed.Successor.ConversationID || item.State != "pending" {
		t.Fatalf("retried item: %+v", item)
	}
}

// An operator's durable input cannot be reported as moved when its queued
// transcript copy failed to save on the successor.
func TestDurableInboxRehomeFailureAndRetry(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	item, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID},
		ItemID: seam.NewOpaqueID(), Content: seam.TextContent("saved operator input"), Mode: "accumulate"})
	if err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err = os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	good := s.transcriptFiles
	s.transcriptFiles = &TranscriptFiles{root: blocked, open: map[string]*transcriptFileState{}}
	moved, moveErr := s.MovePendingInbox(from.ConversationID, to.ConversationID)
	s.transcriptFiles = good
	if moveErr == nil || moved != 0 {
		t.Fatalf("failed durable rehome: moved=%d err=%v", moved, moveErr)
	}
	actual, found := s.ReadInboxItem(item.ItemID)
	if !found || actual.ConversationID != from.ConversationID || actual.State != "pending" {
		t.Fatalf("failed durable item: %+v", actual)
	}
	if moved, err = s.MovePendingInbox(from.ConversationID, to.ConversationID); err != nil || moved != 1 {
		t.Fatalf("durable retry: moved=%d err=%v", moved, err)
	}
	actual, found = s.ReadInboxItem(item.ItemID)
	if !found || actual.ConversationID != to.ConversationID || actual.State != "pending" {
		t.Fatalf("retried durable item: %+v", actual)
	}
	old, err := good.unclaimedInConversation(ctx, string(from.ConversationID))
	if err != nil || len(old) != 0 {
		t.Fatalf("predecessor durable state: %+v %v", old, err)
	}
	current, err := good.unclaimedInConversation(ctx, string(to.ConversationID))
	if err != nil || len(current) != 1 || current[0].ItemID != item.ItemID {
		t.Fatalf("successor durable state: %+v %v", current, err)
	}
}

// A message left waiting in two transcripts is settled in both at the next
// start; nothing is put back in the inbox and no start is refused.
func TestDurableInboxRestoreSettlesLeftoversInEveryHome(t *testing.T) {
	ctx := context.Background()
	s, from, unrelated := rehomeFixture(t)
	item, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID},
		ItemID: seam.NewOpaqueID(), Content: seam.TextContent("saved input"), Mode: "accumulate"})
	if err != nil {
		t.Fatal(err)
	}
	independent, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID},
		ItemID: seam.NewOpaqueID(), Content: seam.TextContent("independent input"), Mode: "accumulate"})
	if err != nil {
		t.Fatal(err)
	}
	copy := item
	copy.ConversationID = unrelated.ConversationID
	if err = appendInboxQueued(unrelated.ConversationID, copy); err != nil {
		t.Fatal(err)
	}
	processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
	reopened := NewStore(s.homes, nil)
	if err = reopened.EnableTranscriptFiles(s.transcriptFiles.root); err != nil {
		t.Fatal(err)
	}
	if err = reopened.RestoreDurableInbox(ctx); err != nil {
		t.Fatalf("start-up settling: %v", err)
	}
	for _, id := range []seam.OpaqueID{item.ItemID, independent.ItemID} {
		if _, found := reopened.ReadInboxItem(id); found {
			t.Fatalf("leftover message %s was put back in the inbox", id)
		}
	}
	for _, conversation := range []seam.OpaqueID{from.ConversationID, unrelated.ConversationID} {
		left, readErr := reopened.transcriptFiles.unclaimedInConversation(ctx, string(conversation))
		if readErr != nil || len(left) != 0 {
			t.Fatalf("leftover facts in %s after start: %+v %v", conversation, left, readErr)
		}
	}
}
