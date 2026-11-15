package conversation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type reentrantVisibilitySink struct{ finish func() }

func (s *reentrantVisibilitySink) Changed(seam.StateTopic, string, int64) { s.finish() }

type panickingVisibilitySink struct {
	f     *flightMemory
	calls int
}

func (s *panickingVisibilitySink) Changed(seam.StateTopic, string, int64) {
	s.f.mu.Lock()
	s.f.mu.Unlock()
	s.f.wakeSequenceMu.Lock()
	s.f.wakeSequenceMu.Unlock()
	s.calls++
	if s.calls == 1 {
		panic("original allocation notification")
	}
	panic("cleanup notification")
}

// A later published wake cannot advance a cursor past an earlier allocation
// that is still deciding whether it will become visible.
func TestWakeVisibilityReservationProtectsCursor(t *testing.T) {
	ctx := context.Background()
	s, other, target := rehomeFixture(t)
	earlier, finish, err := s.reserveWakeVisibility(ctx, target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	wake := rehomeWake(t, s, target)
	if _, err = s.ReadPendingWakes(ctx, target.StandingAgentID, target.ConversationID, 0, 10); err == nil {
		t.Fatal("cursor advanced while an earlier publication was pending")
	}
	if _, err = s.ReadPendingWakes(ctx, other.StandingAgentID, other.ConversationID, 0, 10); err != nil {
		t.Fatalf("unrelated conversation blocked: %v", err)
	}
	sink := &rehomeSink{}
	s.SetStateChangeSink(sink)
	finish() // abort the unused earlier allocation; repeat completion is harmless.
	finish()
	if len(sink.scopes) != 1 || sink.scopes[0] != string(target.ConversationID) {
		t.Fatalf("reservation release invalidations: %v", sink.scopes)
	}
	page, err := s.ReadPendingWakes(ctx, target.StandingAgentID, target.ConversationID, 0, 10)
	if err != nil || len(page.Wakes) != 1 || page.Wakes[0].Admission.WorkOriginID != wake.WorkOriginID || page.Wakes[0].QueueSequence <= earlier {
		t.Fatalf("published wake after reservation: %+v %v", page, err)
	}
	if page.Wakes[0].Admission.WakeSequence == page.Wakes[0].QueueSequence {
		t.Fatal("immutable receipt sequence was replaced by queue visibility sequence")
	}
}

// The first real admission pauses in its host hook while a second one becomes
// visible. The page must wait, then show both in visibility-sequence order.
func TestWakeVisibilityOutOfOrderPublication(t *testing.T) {
	ctx := context.Background()
	s, _, target := rehomeFixture(t)
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	command := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: "goal", CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		Source: target, Destination: target, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"),
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	type admissionResult struct {
		wake seam.WakeAdmission
		err  error
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan admissionResult, 1)
	go func() {
		wake, admitErr := s.AdmitWake(ctx, producer, command, func(context.Context, seam.WakeAdmission) error {
			close(entered)
			<-release
			return nil
		})
		done <- admissionResult{wake, admitErr}
	}()
	select {
	case <-entered:
	case result := <-done:
		t.Fatalf("first admission failed before hook: %v", result.err)
	case <-time.After(3 * time.Second):
		close(release)
		<-done
		t.Fatal("first admission did not reach its hook")
	}
	secondCommand := command
	secondCommand.CommandID, secondCommand.InboxOrigin = seam.NewOpaqueID(), "wake"
	second, secondErr := s.AdmitInboxWake(ctx, producer, secondCommand)
	_, readErr := s.ReadPendingWakes(ctx, target.StandingAgentID, target.ConversationID, 0, 10)
	close(release)
	first := <-done
	if secondErr != nil || first.err != nil || readErr == nil {
		t.Fatalf("publication: first=%v second=%v pending-read=%v", first.err, secondErr, readErr)
	}
	page, err := s.ReadPendingWakes(ctx, target.StandingAgentID, target.ConversationID, 0, 10)
	if err != nil || len(page.Wakes) != 2 || page.Wakes[0].Admission.WorkOriginID != first.wake.WorkOriginID || page.Wakes[1].Admission.WorkOriginID != second.WorkOriginID || page.Wakes[0].QueueSequence >= page.Wakes[1].QueueSequence {
		t.Fatalf("out-of-order publication page: %+v %v", page, err)
	}
}

func TestWakeVisibilitySequenceWaitDoesNotBlockStop(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	wake := rehomeWake(t, s, target)
	producer, err := s.NewWorkProducer(ctx, wake.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	f := s.flight()
	f.wakeSequenceMu.Lock()
	allocation := make(chan error, 1)
	go func() {
		_, finish, reserveErr := s.reserveWakeVisibility(ctx, target.ConversationID)
		if finish != nil {
			finish()
		}
		allocation <- reserveErr
	}()
	deadline := time.After(3 * time.Second)
	for {
		f.mu.Lock()
		pending := f.wakeVisibilityPending[target.ConversationID]
		f.mu.Unlock()
		if pending != 0 {
			break
		}
		select {
		case <-deadline:
			f.wakeSequenceMu.Unlock()
			<-allocation
			t.Fatal("allocation did not reach the sequence wait")
		case <-time.After(time.Millisecond):
		}
	}
	stopped := make(chan error, 1)
	go func() {
		_, stopErr := s.StopWake(ctx, producer, seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: wake.WorkOriginID, ProducerRevision: wake.ProducerRevision})
		stopped <- stopErr
	}()
	select {
	case err = <-stopped:
		if err != nil {
			f.wakeSequenceMu.Unlock()
			<-allocation
			t.Fatalf("stop while allocation waits: %v", err)
		}
	case <-time.After(3 * time.Second):
		f.wakeSequenceMu.Unlock()
		<-allocation
		<-stopped
		t.Fatal("stop blocked behind sequence allocation")
	}
	f.wakeSequenceMu.Unlock()
	if err = <-allocation; err != nil {
		t.Fatalf("allocation: %v", err)
	}
}

func TestWakePublicationRejectsExistingInboxIdentity(t *testing.T) {
	s, target, _ := rehomeFixture(t)
	wake := rehomeWake(t, s, target)
	f := s.flight()
	f.mu.Lock()
	original := f.inbox[wake.WorkOriginID]
	delete(f.wakes, wake.WorkOriginID)
	replay, err := wakePublicationReplay(f, wake, seam.WakeCreateCommand{})
	retained := f.inbox[wake.WorkOriginID]
	f.mu.Unlock()
	if err == nil || replay || retained != original {
		t.Fatalf("existing inbox item was not protected: replay=%v err=%v", replay, err)
	}
	f.mu.Lock()
	delete(f.inbox, wake.WorkOriginID)
	f.inboxSubmissions = map[seam.OpaqueID]*inboxSubmissionAttempt{wake.WorkOriginID: {}}
	_, submissionErr := wakePublicationReplay(f, wake, seam.WakeCreateCommand{})
	delete(f.inboxSubmissions, wake.WorkOriginID)
	f.rehomeAttempts = map[seam.OpaqueID]*inboxRehomeAttempt{wake.WorkOriginID: {}}
	_, rehomeErr := wakePublicationReplay(f, wake, seam.WakeCreateCommand{})
	f.mu.Unlock()
	if submissionErr == nil || rehomeErr == nil {
		t.Fatalf("reserved identity was not protected: submission=%v rehome=%v", submissionErr, rehomeErr)
	}
}

func TestWakeActivationRejectsReservedInboxIdentity(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	wake := rehomeWake(t, s, target)
	producer, err := s.NewWorkProducer(ctx, wake.Producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	f := s.flight()
	f.mu.Lock()
	cmd := f.wakes[wake.WorkOriginID].command
	delete(f.wakes, wake.WorkOriginID)
	delete(f.inbox, wake.WorkOriginID)
	f.inboxSubmissions = map[seam.OpaqueID]*inboxSubmissionAttempt{wake.WorkOriginID: {}}
	f.mu.Unlock()
	if err = s.activatePreparedWake(ctx, producer, cmd, wake); err == nil {
		t.Fatal("wake activation replaced an inbox submission reservation")
	}
	f.mu.Lock()
	delete(f.inboxSubmissions, wake.WorkOriginID)
	f.rehomeAttempts = map[seam.OpaqueID]*inboxRehomeAttempt{wake.WorkOriginID: {}}
	f.mu.Unlock()
	if err = s.activatePreparedWake(ctx, producer, cmd, wake); err == nil {
		t.Fatal("wake activation replaced a rehome reservation")
	}
	f.mu.Lock()
	_, inboxExists := f.inbox[wake.WorkOriginID]
	_, wakeExists := f.wakes[wake.WorkOriginID]
	f.mu.Unlock()
	if inboxExists || wakeExists {
		t.Fatal("a refused wake became visible")
	}
}

func TestWakeVisibilityReservationFailureReleasesTarget(t *testing.T) {
	ctx := context.Background()
	s, _, target := rehomeFixture(t)
	good := s.transcriptFiles
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	s.transcriptFiles = &TranscriptFiles{root: blocked, open: map[string]*transcriptFileState{}}
	_, finish, err := s.reserveWakeVisibility(ctx, target.ConversationID)
	s.transcriptFiles = good
	if err == nil || finish != nil {
		t.Fatalf("failed allocation: finish=%v err=%v", finish != nil, err)
	}
	if _, err = s.ReadPendingWakes(ctx, target.StandingAgentID, target.ConversationID, 0, 10); err != nil {
		t.Fatalf("failed allocation left a reservation: %v", err)
	}
}

func TestWakeVisibilityReleaseCallbackCanReenter(t *testing.T) {
	s, _, target := rehomeFixture(t)
	_, finish, err := s.reserveWakeVisibility(context.Background(), target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	s.SetStateChangeSink(&reentrantVisibilitySink{finish: finish})
	done := make(chan struct{})
	go func() { finish(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("reservation callback could not reenter completion")
	}
}

// The allocator has already persisted its sequence when this injected sink
// panics. Cleanup must clear visibility without reusing that number or hiding
// the original panic, even if the cleanup notification also panics.
func TestWakeVisibilityAllocationPanicReleasesReservation(t *testing.T) {
	s, _, target := rehomeFixture(t)
	f := s.flight()
	sink := &panickingVisibilitySink{f: f}
	s.SetStateChangeSink(sink)
	var observed any
	func() {
		defer func() { observed = recover() }()
		_, _, _ = s.reserveWakeVisibility(context.Background(), target.ConversationID)
	}()
	s.SetStateChangeSink(nil)
	if observed != "original allocation notification" || sink.calls != 2 {
		t.Fatalf("panic=%v notification calls=%d", observed, sink.calls)
	}
	f.mu.Lock()
	pending := f.wakeVisibilityPending[target.ConversationID]
	f.mu.Unlock()
	f.wakeSequenceMu.Lock()
	consumed := f.wakeSeq
	f.wakeSequenceMu.Unlock()
	if pending != 0 || consumed == 0 {
		t.Fatalf("pending=%d consumed=%d", pending, consumed)
	}
	sequence, finish, err := s.reserveWakeVisibility(context.Background(), target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	finish()
	if sequence <= consumed {
		t.Fatalf("reused allocated sequence: consumed=%d next=%d", consumed, sequence)
	}
}
