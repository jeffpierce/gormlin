package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildStopAndCaptureSharePendingBoundary(t *testing.T) {
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	s, _, producer, origin := childStopPlacementFixture(t, func(context.Context, seam.WorkProducerIdentity, int64) error { close(entered); <-release; return nil })
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	rec := st.origins[origin]
	st.mu.Unlock()
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	source := seam.ChildResultSource{Kind: childSourceConversation, OperationID: "source-op", ReceiptID: "source-receipt"}
	cmd := seam.ChildResultCaptureCommand{CommandID: "capture", ChildWorkOriginID: origin, ProducerRevision: 1, Source: source}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result", ReceiptID: "result-receipt", ResultSequence: 1, ChildWorkOriginID: origin, Producer: producer.identity, Child: rec.Admission.Child, Parent: rec.Admission.Destination, Outcome: seam.OutcomeCompleted, Source: source}
	type stopResult struct {
		reply seam.ChildStopReply
		err   error
	}
	done := make(chan stopResult, 1)
	go func() {
		reply, err := s.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1})
		done <- stopResult{reply, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not enter its owner callback")
	}
	hold, err := beginPendingCaptureHold(s.homes.Jobs, origin)
	if err != nil {
		close(release)
		<-done
		t.Fatal(err)
	}
	childCloseoutMu.Lock()
	_, lease, err := s.captureResultInJob(ctx, root, producer.identity, cmd, obs, hold)
	childCloseoutMu.Unlock()
	hold.closeIfDetached()
	var typed seam.TypedError
	if lease != nil || !errors.As(err, &typed) || typed.UnderlyingCause.Type != "child_control_settling" {
		close(release)
		<-done
		t.Fatalf("capture was not held retryably: %v", err)
	}
	other, err := beginPendingSensitiveChildControl(root, "unrelated-origin")
	if err != nil {
		close(release)
		<-done
		t.Fatal(err)
	}
	other()
	close(release)
	got := <-done
	if got.err != nil || got.reply.Stop == nil {
		t.Fatalf("Stop failed: %+v %v", got.reply, got.err)
	}
	hold, err = beginPendingCaptureHold(s.homes.Jobs, origin)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.closeIfDetached()
	childCloseoutMu.Lock()
	_, lease, err = s.captureResultInJob(ctx, root, producer.identity, cmd, obs, hold)
	childCloseoutMu.Unlock()
	if err != nil || lease == nil {
		t.Fatalf("capture retry: %v", err)
	}
	lease.finishVerified()
	job, err := s.homes.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var stored childOriginRecord
	if err = json.Unmarshal(job.Body, &stored); err != nil || job.State != jobfiles.StateCancelled || len(stored.Results) != 1 || stored.Results[0].ResultID != obs.ResultID {
		t.Fatalf("result or later Stop state lost: %+v %s %v", stored.Results, job.State, err)
	}
}

func TestPendingCaptureRefusesStopAndParentAdmission(t *testing.T) {
	ctx := context.Background()
	calls := 0
	s, _, producer, origin := childStopPlacementFixture(t, func(context.Context, seam.WorkProducerIdentity, int64) error { calls++; return nil })
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	rec := st.origins[origin]
	st.mu.Unlock()
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.homes.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	_, cmd, obs, _, _ := pendingCaptureFixture("control")
	cmd.ChildWorkOriginID, obs.ChildWorkOriginID, obs.Producer = origin, origin, producer.identity
	lease, err := reservePendingChildCapture(root, producer.identity, cmd, obs, job, job, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.beginParentChildOperation(ctx, origin, rec.Admission.Destination); err == nil {
		t.Fatal("parent admission crossed pending capture")
	}
	if _, err = s.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1}); err == nil || calls != 0 {
		t.Fatalf("Stop crossed pending capture: %v calls=%d", err, calls)
	}
	lease.finishNoEffect()
	finish, err := s.beginParentChildOperation(ctx, origin, rec.Admission.Destination)
	if err != nil {
		t.Fatal(err)
	}
	finish()
	finish()
	if _, err = s.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1}); err != nil {
		t.Fatal(err)
	}
}

func TestChildCancellationGuardFencesPendingForBothScopes(t *testing.T) {
	ctx := context.Background()
	for _, successor := range []bool{false, true} {
		name := "same_parent"
		if successor {
			name = "successor"
		}
		t.Run(name, func(t *testing.T) {
			s, producer, dispatch, command, accepted := workStopFixture(t)
			if _, err := dispatch.BeginWorkDispatch(ctx, command, accepted); err != nil {
				t.Fatal(err)
			}
			origin := dispatch.command.WorkOriginID
			root, err := s.childCapturePendingRoot()
			if err != nil {
				t.Fatal(err)
			}
			job, err := s.homes.Jobs.Read(string(origin))
			if err != nil {
				t.Fatal(err)
			}
			_, capture, obs, _, _ := pendingCaptureFixture("cancel")
			capture.ChildWorkOriginID, obs.ChildWorkOriginID, obs.Producer = origin, origin, producer.identity
			var scope ChildControlGuard
			active := false
			if successor {
				scope = func(context.Context) (func() (func(), error), func(), error) {
					active = true
					return func() (func(), error) { return func() {}, nil }, func() { active = false }, nil
				}
			}
			pending, err := reservePendingChildCapture(root, producer.identity, capture, obs, job, job, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.GuardLatestChildWorkCancellation(ctx, producer, origin, accepted.OperationID, scope); err == nil || active {
				pending.finishNoEffect()
				t.Fatalf("pending capture allowed cancellation or leaked scope: %v", err)
			}
			pending.finishNoEffect()
			release, err := s.GuardLatestChildWorkCancellation(ctx, producer, origin, accepted.OperationID, scope)
			if err != nil || release == nil || (successor && !active) {
				t.Fatalf("exact cancellation guard: %v", err)
			}
			if pending, err = reservePendingChildCapture(root, producer.identity, capture, obs, job, job, true); err == nil || pending != nil {
				release()
				t.Fatal("capture entered during cancellation effect")
			}
			release()
			release()
			if active {
				t.Fatal("scope retained after effect")
			}
			pending, err = reservePendingChildCapture(root, producer.identity, capture, obs, job, job, true)
			if err != nil {
				t.Fatalf("capture could not retry: %v", err)
			}
			pending.finishNoEffect()
		})
	}
}
