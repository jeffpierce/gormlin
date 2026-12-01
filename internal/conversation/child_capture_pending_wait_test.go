package conversation

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func waitForCaptureWaitRecord(t *testing.T, logs *recordedLog) slog.Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		logs.mu.Lock()
		for _, record := range logs.records {
			if record.Message == "conversation.child.capture_wait" {
				logs.mu.Unlock()
				return record
			}
		}
		logs.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	t.Fatal("capture route did not log that it was waiting for the pending owner")
	return slog.Record{}
}

func pendingCaptureRoute(t *testing.T, ctx context.Context, logs *recordedLog) (*restartProfile, *WorkProducer, seam.ChildResultCaptureCommand, *childCapturePendingLease, string) {
	t.Helper()
	p := newRestartProfile(t, ctx)
	p.log = slog.New(logs)
	p.restart(t, false)
	child := p.admitChild(t, ctx, p.producerIdentity(seam.DAGRunWorkProducerKind, "run-capture-wait"), "worker", true)
	producer := p.producer(t, ctx, child.admission.Producer)
	source := seam.ChildResultSource{Kind: childSourceProvider, OperationID: child.accepted.OperationID, ReceiptID: child.accepted.ReceiptID}
	command := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: child.admission.WorkOriginID, Source: source}

	root, err := p.s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	expected, _, err := p.h.Jobs.ReadRetained(string(command.ChildWorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	next := jobfiles.PrepareActiveReplacement(expected)
	pendingObservation := seam.ChildResultObservation{
		SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1,
		ChildWorkOriginID: command.ChildWorkOriginID, Producer: child.admission.Producer,
		Child: child.admission.Child, Parent: child.admission.Destination, Source: source, Outcome: seam.OutcomeCompleted,
		CreatedAt: time.Now().UTC(),
	}
	pending, err := reservePendingChildCapture(root, child.admission.Producer, command, pendingObservation, expected, next, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pending.release)
	return p, producer, command, pending, root
}

func TestCaptureChildResultWaitsForMatchingPendingOwner(t *testing.T) {
	ctx := context.Background()
	logs := &recordedLog{}
	p, producer, command, pending, _ := pendingCaptureRoute(t, ctx, logs)

	type captureResponse struct {
		observation seam.ChildResultObservation
		err         error
	}
	done := make(chan captureResponse, 1)
	go func() {
		observation, err := p.s.CaptureChildResult(ctx, producer, command)
		done <- captureResponse{observation: observation, err: err}
	}()

	select {
	case result := <-done:
		t.Fatalf("capture route returned while its matching owner was pending: %v", result.err)
	case <-time.After(25 * time.Millisecond):
	}
	record := waitForCaptureWaitRecord(t, logs)
	if record.Level != slog.LevelInfo {
		t.Fatalf("capture wait logged at %s, want INFO", record.Level)
	}
	attrs := map[string]string{}
	record.Attrs(func(attr slog.Attr) bool {
		attrs[attr.Key] = attr.Value.String()
		return true
	})
	if attrs["receipt"] != "true" || attrs["cause_code"] != "child_capture_in_progress" || attrs["source_receipt_id"] != string(command.Source.ReceiptID) {
		t.Fatalf("capture wait receipt omitted its cause or source: %v", attrs)
	}

	pending.release()
	select {
	case result := <-done:
		if result.err != nil || result.observation.ResultID == "" {
			t.Fatalf("capture was refused after its owner finished: %+v %v", result.observation, result.err)
		}
		record, _ := savedChildResults(t, p, command.ChildWorkOriginID)
		if len(record.Results) != 1 || record.Results[0].ResultID != result.observation.ResultID {
			t.Fatalf("capture did not save exactly the returned result: %+v", record.Results)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("capture route did not resume after the pending owner finished")
	}
}

func TestCaptureChildResultWaitUsesCallerContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := &recordedLog{}
	p, producer, command, _, root := pendingCaptureRoute(t, ctx, logs)

	type captureResponse struct{ err error }
	done := make(chan captureResponse, 1)
	go func() {
		_, err := p.s.CaptureChildResult(ctx, producer, command)
		done <- captureResponse{err: err}
	}()
	select {
	case result := <-done:
		t.Fatalf("capture route returned before caller context ended: %v", result.err)
	case <-time.After(25 * time.Millisecond):
	}
	_ = waitForCaptureWaitRecord(t, logs)
	cancel()

	select {
	case result := <-done:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatalf("cancelled capture wait returned %v, want context cancellation", result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("capture wait ignored its caller context")
	}
	if err := checkPendingChildCaptureOrigin(root, command.ChildWorkOriginID); err == nil {
		t.Fatal("a cancelled waiter cleared the owner's pending capture exclusion")
	}
}
