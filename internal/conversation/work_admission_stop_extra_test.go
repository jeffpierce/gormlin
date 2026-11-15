package conversation

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkStopWinsBeforeAdmissionEffect(t *testing.T) {
	s, producer, dispatch, command, accepted := workStopFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	s.workDispatchValidator = func(context.Context, uint64, seam.WorkBindingIntent, seam.Accepted) error {
		close(entered)
		<-release
		return nil
	}
	done := make(chan error, 1)
	go func() { _, err := dispatch.BeginWorkDispatch(context.Background(), command, accepted); done <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("dispatch did not reach the pre-admission validator")
	}
	stop, err := s.StopChildWorkForOrigin(context.Background(), producer, "stop", dispatch.command.WorkOriginID)
	close(release)
	if err != nil || stop.Disposition != "stopped" || stop.Stop == nil {
		t.Fatalf("pre-admission Stop: %+v %v", stop, err)
	}
	var typed seam.TypedError
	if err = <-done; !errors.As(err, &typed) || typed.Code != seam.CodeCancelled {
		t.Fatalf("stopped child entered admission: %v", err)
	}
	if _, found := dispatchIntentFor(string(accepted.OperationID)); found {
		t.Fatal("stopped child created a process dispatch owner")
	}
}

func TestPendingWorkStopCallbackFailureRemainsUnconfirmed(t *testing.T) {
	s, producer, dispatch, command, accepted := workStopFixture(t)
	barrier := &appendBarrier{Context: context.Background(), entered: make(chan struct{}), release: make(chan struct{})}
	callbackFailure := errors.New("synthetic cancellation owner failure")
	var calls atomic.Int32
	done := make(chan error, 1)
	go func() {
		_, err := dispatch.BeginWorkDispatchWithStop(barrier, command, accepted, func(ctx context.Context, cause seam.WorkStopCause) (seam.CancelOutcome, error) {
			calls.Add(1)
			if ctx.Err() != nil || cause != seam.WorkStopParent {
				t.Errorf("callback lost stop authority: context=%v cause=%q", ctx.Err(), cause)
			}
			return seam.CancelNotFound, callbackFailure
		})
		done <- err
	}()
	select {
	case <-barrier.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("admission did not reach append")
	}
	stopCtx, cancel := context.WithCancel(context.Background())
	_, err := s.StopChildWorkForOrigin(stopCtx, producer, "stop", dispatch.command.WorkOriginID, seam.WorkStopParent)
	cancel()
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.As(err, &pending) || pending.OperationID != accepted.OperationID {
		close(barrier.release)
		t.Fatalf("Stop lost its exact pending operation: %v", err)
	}
	close(barrier.release)
	if err = <-done; !errors.As(err, &pending) || !errors.Is(err, callbackFailure) {
		t.Fatalf("callback failure did not hold admission: %v", err)
	}
	_, err = s.StopChildWorkForOrigin(context.Background(), producer, "retry", dispatch.command.WorkOriginID, seam.WorkStopOperator)
	if !errors.As(err, &pending) || pending.OperationID != accepted.OperationID || !errors.Is(err, callbackFailure) || calls.Load() != 1 {
		t.Fatalf("retry lost the same unconfirmed operation: err=%v calls=%d", err, calls.Load())
	}
	if has, err := s.WorkInvocationPresence(dispatch.command.WorkOriginID); has || !errors.As(err, &pending) || pending.OperationID != accepted.OperationID {
		t.Fatalf("presence read treated pending as an absence: has=%v err=%v", has, err)
	}
}

func TestChildStopPreventsLateExecutionPublication(t *testing.T) {
	s, producer, dispatch, _, _ := workStopFixture(t)
	s.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error { return nil })
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	admission := st.origins[dispatch.command.WorkOriginID].Admission
	st.mu.Unlock()
	binding := admission.Binding
	enrollment := seam.WorkExecutionEnroll{WorkOriginID: admission.WorkOriginID, ProducerRevision: 1, ExpectedConfigRevision: 1, ParentBinding: &binding}
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	hook := &ChildAdmissionCommitHook{Activate: func(_ context.Context, _ seam.ChildAdmission, publish func() error) error {
		close(entered)
		<-release
		return publish()
	}}
	go func() {
		done <- s.finishOrdinaryChildAdmission(context.Background(), producer, admission, []seam.WorkExecutionEnroll{enrollment}, hook)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("activation did not reach publication")
	}
	stop, err := s.StopChildWorkForOrigin(context.Background(), producer, "stop", admission.WorkOriginID)
	close(release)
	if err != nil || stop.Disposition != "stopped" {
		t.Fatalf("Stop before publication: %+v %v", stop, err)
	}
	var typed seam.TypedError
	if err = <-done; !errors.As(err, &typed) || typed.Code != seam.CodeCancelled {
		t.Fatalf("late enrollment was not refused: %v", err)
	}
	work.mu.Lock()
	_, exists := work.enrollments[admission.WorkOriginID]
	work.mu.Unlock()
	if exists {
		t.Fatal("stopped child acquired a late execution enrollment")
	}
}

func TestAdmittedChildStopDoesNotWaitForUnrelatedWorkValidator(t *testing.T) {
	s, producer, dispatch, command, accepted := workStopFixture(t)
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	other := st.origins[dispatch.command.WorkOriginID]
	st.mu.Unlock()
	origin, operation := seam.NewOpaqueID(), seam.NewOpaqueID()
	other.Admission.WorkOriginID = origin
	other.Admission.CommandID = seam.NewOpaqueID()
	other.Admission.OperationID = seam.NewOpaqueID()
	other.Admission.ReceiptID = seam.NewOpaqueID()
	if err := s.saveChildOrigin(other); err != nil {
		t.Fatal(err)
	}
	if err := admitDispatchIntent(dispatchIntent{OperationID: string(operation), CommandID: string(seam.NewOpaqueID()), ConversationID: string(other.Admission.Child.ConversationID), CommandJSON: "{}", State: "accepted", Active: true}); err != nil {
		t.Fatal(err)
	}
	work.mu.Lock()
	work.invocations[origin] = []workInvocationStored{{OperationID: string(operation), Invocation: seam.WorkInvocation{WorkOriginID: origin, Sequence: 1, Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: operation}}}}}
	work.mu.Unlock()
	t.Cleanup(func() {
		work.mu.Lock()
		delete(work.origins, origin)
		delete(work.invocations, origin)
		delete(work.stops, origin)
		work.mu.Unlock()
		journal.mu.Lock()
		delete(journal.intents, string(operation))
		journal.mu.Unlock()
		workAdmissionBoundaries.Delete(origin)
	})
	entered, release := make(chan struct{}), make(chan struct{})
	s.workDispatchValidator = func(context.Context, uint64, seam.WorkBindingIntent, seam.Accepted) error {
		close(entered)
		<-release
		return nil
	}
	done := make(chan error, 1)
	go func() { _, err := dispatch.BeginWorkDispatch(context.Background(), command, accepted); done <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("unrelated validator did not block")
	}
	type stopResult struct {
		reply seam.WorkerRosterStopReply
		err   error
	}
	stopped := make(chan stopResult, 1)
	go func() {
		reply, err := s.StopChildWorkForOrigin(context.Background(), producer, "stop-other", origin)
		stopped <- stopResult{reply, err}
	}()
	select {
	case got := <-stopped:
		if got.err != nil || got.reply.Disposition != "cancel_requested" || got.reply.Invocation == nil || got.reply.Invocation.Accepted.OperationID != operation {
			close(release)
			t.Fatalf("unrelated Stop lost its exact invocation: %+v %v", got.reply, got.err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("unrelated Stop waited for the global work writer")
	}
	close(release)
	<-done
}
