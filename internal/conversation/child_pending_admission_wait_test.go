package conversation

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type childWaitEventHandler struct {
	next slog.Handler
	seen chan slog.Record
}

type childWaitLogBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *childWaitLogBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(data)
}

func (b *childWaitLogBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.Buffer.Bytes()...)
}

func (b *childWaitLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}

func (h *childWaitEventHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *childWaitEventHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == "conversation.child.control_wait" {
		select {
		case h.seen <- record.Clone():
		default:
		}
	}
	return h.next.Handle(ctx, record)
}

func (h *childWaitEventHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &childWaitEventHandler{next: h.next.WithAttrs(attrs), seen: h.seen}
}

func (h *childWaitEventHandler) WithGroup(name string) slog.Handler {
	return &childWaitEventHandler{next: h.next.WithGroup(name), seen: h.seen}
}

func waitForChildControlWait(t *testing.T, ctx context.Context, events <-chan slog.Record, completed <-chan error, action string) {
	t.Helper()
	select {
	case record := <-events:
		cause := ""
		record.Attrs(func(attr slog.Attr) bool {
			if attr.Key == "cause_type" {
				cause = attr.Value.String()
			}
			return true
		})
		if cause != "child_control_pending" {
			t.Fatalf("wait diagnostic cause = %q", cause)
		}
	case err := <-completed:
		t.Fatalf("%s returned instead of waiting for admission: %v", action, err)
	case <-ctx.Done():
		t.Fatalf("%s did not reach the pending-admission wait", action)
	}
}

func TestChildCancellationWaitsForPendingAdmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, producer, dispatch, _, _ := workStopFixture(t)
	var observedLog childWaitLogBuffer
	waitEvents := make(chan slog.Record, 1)
	s.log = slog.New(&childWaitEventHandler{next: slog.NewTextHandler(&observedLog, nil), seen: waitEvents})

	var active atomic.Bool
	adapter := &childCancelGuardAdapter{entered: make(chan struct{}), cancelled: make(chan bool, 1), scope: &active}
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	candidate, err := runtime.Prepare(1, []providerruntime.PreparedBinding{{Binding: binding, Metadata: seam.UsageBindingMetadata{VendorID: "synthetic", BillingLaneID: "payer", IntendedClass: "metered-api"}, CredentialReference: "credential", CredentialGeneration: 1, ExpectedAuthClass: seam.AuthClassAPIKey, Credential: stopWitnessCredential{}, Adapter: adapter}}, []providerruntime.ResourceOwner{{Key: providerruntime.ResourceKey{RouteInstanceID: binding.RouteInstanceID, Generation: 1}, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	authority := message.New(message.Config{Runtime: runtime, Store: s, Journal: s, UsageStore: stopWitnessUsage{}, Classifier: stopWitnessClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1)})
	t.Cleanup(authority.Close)
	sink := &stopWitnessSink{results: make(chan seam.Result, 1)}
	sent, err := authority.SendWork(ctx, dispatch, sink)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-adapter.entered:
	case <-ctx.Done():
		t.Fatal("synthetic message owner did not dispatch")
	}
	origin, operation := dispatch.command.WorkOriginID, sent.Accepted.OperationID

	boundary := workAdmissionBoundaryFor(origin)
	boundary.mu.Lock()
	boundary.pending = &pendingWorkAdmission{operation: "pending-admission"}
	signalWorkAdmissionBoundaryLocked(boundary)
	boundary.mu.Unlock()

	guard := func(context.Context) (func() (func(), error), func(), error) {
		return func() (func(), error) { return func() {}, nil }, func() {}, nil
	}
	stopResult := make(chan error, 1)
	go func() {
		_, stopErr := s.StopUnadmittedChildWithGuard(ctx, producer, seam.ChildStopCommand{
			CommandID: seam.NewOpaqueID(), ChildWorkOriginID: origin, ProducerRevision: 1,
		}, guard)
		stopResult <- stopErr
	}()
	waitForChildControlWait(t, ctx, waitEvents, stopResult, "child stop")
	select {
	case err := <-stopResult:
		t.Fatalf("child stop completed before the admission settled: %v", err)
	default:
	}
	boundary.mu.Lock()
	boundary.pending = nil
	signalWorkAdmissionBoundaryLocked(boundary)
	boundary.mu.Unlock()
	select {
	case err := <-stopResult:
		if err != nil {
			t.Fatalf("child stop after admission settlement: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("child stop did not resume after admission settlement")
	}

	boundary.mu.Lock()
	boundary.pending = &pendingWorkAdmission{operation: "pending-cancel-admission"}
	signalWorkAdmissionBoundaryLocked(boundary)
	boundary.mu.Unlock()
	result := make(chan error, 1)
	go func() {
		_, cancelErr := authority.CancelWithGuard(ctx, operation, message.CancellationCauseOperatorStop, func(guardCtx context.Context, target seam.OpaqueID) (func(), error) {
			return s.GuardLatestChildWorkCancellation(guardCtx, producer, origin, target, nil)
		})
		result <- cancelErr
	}()
	waitForChildControlWait(t, ctx, waitEvents, result, "cancellation")
	select {
	case err := <-result:
		t.Fatalf("cancellation completed before the admission settled: %v", err)
	default:
	}
	select {
	case <-adapter.cancelled:
		t.Fatal("pending admission allowed cancellation to reach the message owner")
	default:
	}

	boundary.mu.Lock()
	boundary.pending = nil
	signalWorkAdmissionBoundaryLocked(boundary)
	boundary.mu.Unlock()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("cancellation after admission settlement: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("cancellation did not resume after admission settlement")
	}
	if !bytes.Contains(observedLog.Bytes(), []byte("receipt=true")) || !bytes.Contains(observedLog.Bytes(), []byte("cause_type=child_control_pending")) {
		t.Fatalf("pending wait diagnostic was not retained: %s", observedLog.String())
	}
	select {
	case <-adapter.cancelled:
	case <-ctx.Done():
		t.Fatal("resumed cancellation did not reach the message owner")
	}
	select {
	case <-sink.results:
	case <-ctx.Done():
		t.Fatal("synthetic cancellation did not settle")
	}
}
