package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type childCancelGuardAdapter struct {
	entered   chan struct{}
	cancelled chan bool
	scope     *atomic.Bool
}

func (*childCancelGuardAdapter) BindingID() seam.OpaqueID { return "binding" }
func (a *childCancelGuardAdapter) Dispatch(ctx context.Context, _ seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
	close(a.entered)
	<-ctx.Done()
	a.cancelled <- a.scope.Load()
	return seam.DispatchOutcome{}, ctx.Err()
}

func TestChildCancellationGuardReachesActualMessageOwner(t *testing.T) {
	for _, successor := range []bool{false, true} {
		name := "same_parent"
		if successor {
			name = "synthetic_successor_scope"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, producer, dispatch, _, _ := workStopFixture(t)
			var observedLog childWaitLogBuffer
			s.log = slog.New(slog.NewTextHandler(&observedLog, nil))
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
			case <-time.After(5 * time.Second):
				t.Fatal("synthetic message owner did not dispatch")
			}
			origin, operation := dispatch.command.WorkOriginID, sent.Accepted.OperationID
			root, err := s.childCapturePendingRoot()
			if err != nil {
				t.Fatal(err)
			}
			job, err := s.homes.Jobs.Read(string(origin))
			if err != nil {
				t.Fatal(err)
			}
			_, capture, observation, _, _ := pendingCaptureFixture("message-cancel")
			capture.ChildWorkOriginID, observation.ChildWorkOriginID, observation.Producer = origin, origin, producer.identity
			pending, err := reservePendingChildCapture(root, producer.identity, capture, observation, job, job, true)
			if err != nil {
				t.Fatal(err)
			}
			var scope ChildControlGuard
			if successor {
				scope = func(context.Context) (func() (func(), error), func(), error) {
					active.Store(true)
					return func() (func(), error) { return func() {}, nil }, func() { active.Store(false) }, nil
				}
			}
			guard := func(guardCtx context.Context, target seam.OpaqueID) (func(), error) {
				return s.GuardLatestChildWorkCancellation(guardCtx, producer, origin, target, scope)
			}
			if _, err = authority.CancelWithGuard(ctx, operation, message.CancellationCauseOperatorStop, guard); err == nil {
				pending.release()
				t.Fatal("pending capture allowed message cancellation")
			}
			select {
			case <-adapter.cancelled:
				pending.release()
				t.Fatal("refused cancellation reached adapter")
			default:
			}
			pending.release()
			work.mu.Lock()
			invocations := work.invocations[origin]
			previousOriginJSON := invocations[len(invocations)-1].OriginJSON
			var retained seam.AcceptedOrigin
			if err = json.Unmarshal([]byte(previousOriginJSON), &retained); err != nil {
				work.mu.Unlock()
				t.Fatal(err)
			}
			retained.Work.InvocationID = "superseded-invocation"
			replacement, marshalErr := json.Marshal(retained)
			if marshalErr != nil {
				work.mu.Unlock()
				t.Fatal(marshalErr)
			}
			invocations[len(invocations)-1].OriginJSON = string(replacement)
			work.invocations[origin] = invocations
			work.mu.Unlock()
			t.Cleanup(func() {
				work.mu.Lock()
				current := work.invocations[origin]
				current[len(current)-1].OriginJSON = previousOriginJSON
				work.invocations[origin] = current
				work.mu.Unlock()
			})
			outcome, err := authority.CancelWithGuard(ctx, operation, message.CancellationCauseOperatorStop, guard)
			if err != nil || outcome != seam.CancelEffectUnobserved {
				t.Fatalf("retry cancellation: %s %v", outcome, err)
			}
			if !strings.Contains(observedLog.String(), "conversation.child.cancel_unobserved") ||
				!strings.Contains(observedLog.String(), "cause_type=latest_invocation_changed") {
				t.Fatalf("latest-invocation cause was not retained in diagnostics: %s", observedLog.String())
			}
			select {
			case held := <-adapter.cancelled:
				if held {
					t.Fatal("callback ran under successor scope")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("actual message cancellation did not reach synthetic adapter")
			}
			select {
			case <-sink.results:
			case <-time.After(5 * time.Second):
				t.Fatal("synthetic cancellation did not settle")
			}
		})
	}
}
