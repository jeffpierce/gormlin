package conversation

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func localGateArchiveFixture(t *testing.T) (*Store, seam.ConversationCoordinate) {
	t.Helper()
	s, from, _ := rehomeFixture(t)
	s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) { return nil, nil })
	return s, from
}
func localGateCommand(id seam.OpaqueID) seam.InboxSubmit {
	return seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: id}, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("retained input"), Mode: "accumulate"}
}
func TestLocalArchiveEnqueueOrdering(t *testing.T) {
	for _, action := range []string{"archive", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, from := localGateArchiveFixture(t)
			ctx := context.Background()
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) {
				once.Do(func() { close(entered); <-release })
				return nil, nil
			})
			done := make(chan error, 1)
			go func() {
				cmd := seam.ConversationArchiveCommand{ConversationID: from.ConversationID}
				var err error
				if action == "archive" {
					_, err = s.ArchiveConversation(ctx, cmd)
				} else {
					_, err = s.DeleteConversation(ctx, cmd)
				}
				done <- err
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("archive preflight did not start")
			}
			cmd := localGateCommand(from.ConversationID)
			item, err := s.SubmitInbox(ctx, cmd)
			if err != nil {
				close(release)
				t.Fatal(err)
			}
			close(release)
			select {
			case err = <-done:
				if err == nil {
					t.Fatal("destructive action accepted newly queued input")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("archive did not return")
			}
			found, ok := s.ReadInboxItem(item.ItemID)
			if !ok || found.State != "pending" {
				t.Fatalf("queued item %+v", found)
			}
			retained, err := s.transcriptFiles.unclaimedInConversation(ctx, string(from.ConversationID))
			if err != nil || len(retained) != 1 || retained[0].ItemID != item.ItemID {
				t.Fatalf("retained=%+v err=%v", retained, err)
			}
		})
	}
}
func TestLocalArchiveFirstRefusesEnqueue(t *testing.T) {
	for _, action := range []string{"archive", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, from := localGateArchiveFixture(t)
			ctx := context.Background()
			cmd := seam.ConversationArchiveCommand{ConversationID: from.ConversationID}
			var err error
			if action == "archive" {
				_, err = s.ArchiveConversation(ctx, cmd)
			} else {
				_, err = s.DeleteConversation(ctx, cmd)
			}
			if err != nil {
				t.Fatal(err)
			}
			submitted := localGateCommand(from.ConversationID)
			if _, err = s.SubmitInbox(ctx, submitted); err == nil {
				t.Fatal("enqueue accepted missing active conversation")
			}
			active, _, err := s.transcriptFiles.path(string(from.ConversationID))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = os.Stat(active); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("active transcript recreated: %v", err)
			}
		})
	}
}
func TestLocalArchiveGateCancellationHasNoEffect(t *testing.T) {
	s, from := localGateArchiveFixture(t)
	held, err := s.homes.ConversationLifecycle().Acquire(context.Background(), string(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	cmd := localGateCommand(from.ConversationID)
	go func() { _, err := s.SubmitInbox(ctx, cmd); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("enqueue escaped held lease: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel=%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled enqueue stuck")
	}
	if _, found := s.ReadInboxItem(cmd.ItemID); found {
		t.Fatal("cancelled enqueue inserted item")
	}
}
func TestLocalCommittedSuccessorRefusesOldTarget(t *testing.T) {
	s, from, to := rehomeFixture(t)
	id := seam.NewOpaqueID()
	hub.mu.Lock()
	hub.rollovers[id] = &rolloverRecord{view: seam.ContextRollover{CommandID: id, Phase: "committed", Predecessor: from, Successor: &to}}
	hub.rolloverOrder = append(hub.rolloverOrder, id)
	hub.mu.Unlock()
	cmd := localGateCommand(from.ConversationID)
	if _, err := s.SubmitInbox(context.Background(), cmd); !errors.Is(err, seam.ErrInboxSuccessorChanged) {
		t.Fatalf("old-target result %v", err)
	}
	if _, found := s.ReadInboxItem(cmd.ItemID); found {
		t.Fatal("stale target wrote an item")
	}
}

type localGateReentrySink struct {
	store *Store
	cmd   seam.InboxSubmit
	once  atomic.Bool
	mu    sync.Mutex
	err   error
}

func (s *localGateReentrySink) Changed(_ seam.StateTopic, _ string, _ int64) {
	if !s.once.CompareAndSwap(false, true) {
		return
	}
	_, err := s.store.SubmitInbox(context.Background(), s.cmd)
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

func TestLocalEnqueueReentrantSinkAfterLease(t *testing.T) {
	s, from := localGateArchiveFixture(t)
	inner := localGateCommand(from.ConversationID)
	sink := &localGateReentrySink{store: s, cmd: inner}
	s.SetStateChangeSink(sink)
	outer := localGateCommand(from.ConversationID)
	localFinish(t, func() error { _, err := s.SubmitInbox(context.Background(), outer); return err })
	sink.mu.Lock()
	callbackErr := sink.err
	sink.mu.Unlock()
	if !sink.once.Load() || callbackErr != nil {
		t.Fatalf("reentrant enqueue err=%v", callbackErr)
	}
	if _, found := s.ReadInboxItem(inner.ItemID); !found {
		t.Fatal("reentrant enqueue was not retained")
	}
}

func TestLocalArchiveWaitCancellationPreservesTranscript(t *testing.T) {
	s, from := localGateArchiveFixture(t)
	held, err := s.homes.ConversationLifecycle().Acquire(context.Background(), string(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	entered := make(chan struct{})
	var once sync.Once
	s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) {
		once.Do(func() { close(entered) })
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: from.ConversationID})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("archive preflight did not run")
	}
	select {
	case err := <-done:
		t.Fatalf("archive escaped held lease: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("archive cancel=%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("archive cancellation stuck")
	}
	if _, err := readCoordinate(context.Background(), from.ConversationID); err != nil {
		t.Fatalf("cancelled archive changed transcript: %v", err)
	}
}

func TestLocalArchiveLeasesCommittedPredecessor(t *testing.T) {
	s, from := localGateArchiveFixture(t)
	id := seam.NewOpaqueID()
	start := seam.ContextRolloverStart{CommandID: id, ExpectedHeadID: from.HeadID, ExpectedGeneration: from.Generation}
	view := seam.ContextRollover{CommandID: id, Phase: "handoff_ready", Predecessor: from, Bootstrap: "handoff"}
	hub.mu.Lock()
	hub.rollovers[id] = &rolloverRecord{view: view, start: start}
	hub.rolloverOrder = append(hub.rolloverOrder, id)
	hub.mu.Unlock()
	committed, err := s.CommitContextRollover(context.Background(), id)
	if err != nil || committed.Successor == nil {
		t.Fatalf("rollover=%+v err=%v", committed, err)
	}
	held, err := s.homes.ConversationLifecycle().Acquire(context.Background(), string(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: committed.Successor.ConversationID})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("archive escaped predecessor lease: %v", err)
	case <-time.After(60 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("archive cancellation=%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("archive cancellation stuck")
	}
}

func TestLocalArchiveWaitDoesNotBlockOtherWakeStop(t *testing.T) {
	s, from, other := rehomeFixture(t)
	wake := rehomeWake(t, s, other)
	producer, err := s.NewWorkProducer(context.Background(), wake.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.homes.ConversationLifecycle().Acquire(context.Background(), string(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	entered := make(chan struct{})
	var once sync.Once
	s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) {
		once.Do(func() { close(entered) })
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: from.ConversationID})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("archive preflight did not run")
	}
	select {
	case err := <-done:
		t.Fatalf("archive escaped held lease: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	var stop seam.WakeStopReply
	localFinish(t, func() error {
		var stopErr error
		stop, stopErr = s.StopWake(context.Background(), producer, seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: wake.WorkOriginID, ProducerRevision: 1})
		return stopErr
	})
	if stop.Disposition != "stopped" {
		t.Fatalf("stop=%+v", stop)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("archive cancellation=%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("archive cancellation stuck")
	}
}
