package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type workResumeReentrySink struct {
	s            *Store
	conversation seam.OpaqueID
	results      chan error
}

func (sink *workResumeReentrySink) Changed(_ seam.StateTopic, _ string, _ int64) {
	coverage := &acceptedWorkShards[acceptedWorkShard(sink.conversation)]
	if !coverage.TryLock() {
		select {
		case sink.results <- errors.New("goal coverage lock remains held"):
		default:
		}
		return
	}
	coverage.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	releaseChoice, err := acquireChoiceTransaction(ctx, sink.conversation)
	if err == nil {
		lease, leaseErr := sink.s.homes.ConversationLifecycle().Acquire(ctx, string(sink.conversation))
		if leaseErr == nil {
			lease.Release()
		}
		releaseChoice()
		err = leaseErr
	}
	select {
	case sink.results <- err:
	default:
	}
}

func TestWorkAdmissionReconcileExactOwnerAndDeferredCallbacks(t *testing.T) {
	s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
	previous := stateSink.Load()
	sink := &workResumeReentrySink{s: s, conversation: cmd.ConversationID, results: make(chan error, 16)}
	s.SetStateChangeSink(sink)
	defer stateSink.Store(previous)
	if err := s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-sink.results:
		if err != nil {
			t.Fatalf("notification reentered while owner held: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reconciliation did not publish a notification")
	}
	stored, err := s.readRetainedWorkAdmission(context.Background(), cmd.ConversationID, dispatch.command.WorkOriginID, cmd.CommandID, normalizedWorkSequence(dispatch.command.Sequence))
	if err != nil || !stored.Found || stored.Accepted.OperationID != accepted.OperationID || stored.Origin.Work.InvocationID != dispatch.invocationID {
		t.Fatalf("reconciled admission differs from original: %+v %v", stored, err)
	}
	choice, found, err := loadConversationChoice(context.Background(), cmd.ConversationID)
	if err != nil || !found || choice.route == nil || !seam.SameRouteModelSelection(*choice.route, accepted.SelectedRouteModel.RouteModelIntent) {
		t.Fatalf("reconciled route choice: %+v %v %v", choice, found, err)
	}
	if err = s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err != nil {
		t.Fatalf("exact retry: %v", err)
	}
}

func TestWorkAdmissionReconcileBlocksArchiveButNotStopOrOtherChoice(t *testing.T) {
	s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
	barrier := &appendBarrier{Context: ctx, entered: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-barrier.release:
		default:
			close(barrier.release)
		}
	}()
	done := make(chan error, 1)
	go func() { done <- s.reconcileDispatchAdmission(barrier, cmd, accepted, &dispatch.command) }()
	select {
	case <-barrier.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("reconciliation did not reach append")
	}
	other := seam.NewOpaqueID()
	for choiceTransactionShard(other) == choiceTransactionShard(cmd.ConversationID) {
		other = seam.NewOpaqueID()
	}
	otherCtx, cancelOther := context.WithTimeout(context.Background(), time.Second)
	defer cancelOther()
	releaseOther, err := acquireChoiceTransaction(otherCtx, other)
	if err != nil {
		t.Fatalf("unrelated choice blocked: %v", err)
	}
	releaseOther()
	stopDone := make(chan error, 1)
	go func() {
		_, stopErr := s.StopChildWorkForOrigin(context.Background(), dispatch.producer, "stop", dispatch.command.WorkOriginID)
		stopDone <- stopErr
	}()
	select {
	case stopErr := <-stopDone:
		var unsettled *seam.WorkAdmissionUnsettledError
		if !errors.As(stopErr, &unsettled) || unsettled.OperationID != accepted.OperationID {
			t.Fatalf("Stop did not expose exact pending operation: %v", stopErr)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop waited on transcript I/O")
	}
	leaseCtx, cancelLease := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancelLease()
	if lease, leaseErr := s.homes.ConversationLifecycle().Acquire(leaseCtx, string(cmd.ConversationID)); !errors.Is(leaseErr, context.DeadlineExceeded) {
		if lease != nil {
			lease.Release()
		}
		t.Fatalf("archive lifecycle was not fenced: %v", leaseErr)
	}
	// An archive asked for while the original operation is active waits for it
	// (holding no lock the reconciliation needs) instead of being refused.
	archiveCtx, cancelArchive := context.WithCancel(context.Background())
	defer cancelArchive()
	archiveDone := make(chan error, 1)
	go func() {
		_, archiveErr := s.ArchiveConversation(archiveCtx, seam.ConversationArchiveCommand{ConversationID: cmd.ConversationID, By: "fixture"})
		archiveDone <- archiveErr
	}()
	select {
	case archiveErr := <-archiveDone:
		t.Fatalf("archive applied while the original operation was active: %v", archiveErr)
	case <-time.After(100 * time.Millisecond):
	}
	close(barrier.release)
	if err = <-done; err != nil {
		t.Fatalf("reconciliation after release: %v", err)
	}
	cancelArchive()
	select {
	case archiveErr := <-archiveDone:
		// Either it applied, only once the operation was no longer active, or its wait was cancelled.
		if active, _ := activeDispatchFor(context.Background(), cmd.ConversationID); (archiveErr == nil && active) || (archiveErr != nil && !errors.Is(archiveErr, context.Canceled)) {
			t.Fatalf("archive=%v with the operation active=%v", archiveErr, active)
		} else if archiveErr == nil {
			return
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled archive wait stuck")
	}
	if _, err = readCoordinate(context.Background(), cmd.ConversationID); err != nil {
		t.Fatalf("archive moved the conversation while its operation was active: %v", err)
	}
}
