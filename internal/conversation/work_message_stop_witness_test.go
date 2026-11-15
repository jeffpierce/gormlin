package conversation

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type stopWitnessAdapter struct{ calls atomic.Int32 }

func (*stopWitnessAdapter) BindingID() seam.OpaqueID { return "binding" }
func (a *stopWitnessAdapter) Dispatch(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
	a.calls.Add(1)
	return seam.DispatchOutcome{}, errors.New("synthetic provider must not run")
}

type stopWitnessCredential struct{}

func (stopWitnessCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (stopWitnessCredential) Generation() int64                       { return 1 }
func (stopWitnessCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

type stopWitnessUsage struct{}

func (stopWitnessUsage) BeginAttempt(context.Context, seam.UsageAttribution) error { return nil }
func (stopWitnessUsage) MarkEffect(context.Context, seam.OpaqueID, seam.UsageEffect) error {
	return nil
}
func (stopWitnessUsage) Observe(context.Context, seam.OpaqueID, seam.UsageObservation) error {
	return nil
}
func (stopWitnessUsage) FinishAttempt(context.Context, seam.OpaqueID, seam.UsageAttemptResult) error {
	return nil
}

type stopWitnessClassifier struct{}

func (stopWitnessClassifier) Classify(_ context.Context, evidence seam.ClassificationEvidence) seam.TypedError {
	return seam.TypedError{Code: seam.CodeCancelled, Phase: evidence.Phase, Message: "synthetic cancellation"}
}

type stopWitnessSink struct{ results chan seam.Result }

func (*stopWitnessSink) Accepted(seam.Accepted) error      { return nil }
func (s *stopWitnessSink) Result(result seam.Result) error { s.results <- result; return nil }
func (*stopWitnessSink) Error(seam.ErrorEvent) error       { return nil }
func (*stopWitnessSink) Emit(seam.StreamEvent) error       { return nil }

func TestRealSendWorkPendingStopAndAdmissionFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "append_succeeds"
		if fail {
			name = "append_fails"
		}
		t.Run(name, func(t *testing.T) {
			s, producer, dispatch, _, _ := workStopFixture(t)
			adapter := &stopWitnessAdapter{}
			runtime := providerruntime.New(providerruntime.Options{})
			t.Cleanup(runtime.Close)
			binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
			candidate, err := runtime.Prepare(1, []providerruntime.PreparedBinding{{Binding: binding, Metadata: seam.UsageBindingMetadata{VendorID: "synthetic", BillingLaneID: "payer", IntendedClass: "metered-api"}, CredentialReference: "credential", CredentialGeneration: 1, ExpectedAuthClass: seam.AuthClassAPIKey, Credential: stopWitnessCredential{}, Adapter: adapter}}, []providerruntime.ResourceOwner{{Key: providerruntime.ResourceKey{RouteInstanceID: binding.RouteInstanceID, Generation: 1}, Close: func(context.Context) error { return nil }}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = runtime.Activate(context.Background(), 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
				return providerruntime.Committed, nil
			}); err != nil {
				t.Fatal(err)
			}
			authority := message.New(message.Config{Runtime: runtime, Store: s, Journal: s, UsageStore: stopWitnessUsage{}, Classifier: stopWitnessClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1)})
			t.Cleanup(authority.Close)
			barrier := &appendBarrier{Context: context.Background(), entered: make(chan struct{}), release: make(chan struct{})}
			if fail {
				barrier.failure = errors.New("synthetic append failure")
			}
			sink := &stopWitnessSink{results: make(chan seam.Result, 1)}
			type sendResult struct {
				result seam.WorkSendResult
				err    error
			}
			done := make(chan sendResult, 1)
			go func() { result, err := authority.SendWork(barrier, dispatch, sink); done <- sendResult{result, err} }()
			select {
			case <-barrier.entered:
			case <-time.After(5 * time.Second):
				close(barrier.release)
				t.Fatal("real SendWork did not reach transcript admission")
			}
			_, stopErr := s.StopChildWorkForOrigin(context.Background(), producer, "stop", dispatch.command.WorkOriginID, seam.WorkStopParent)
			var pending *seam.WorkAdmissionUnsettledError
			if !errors.As(stopErr, &pending) || pending.OperationID == "" {
				close(barrier.release)
				t.Fatalf("pending Stop did not return exact unconfirmed operation: %v", stopErr)
			}
			operation := pending.OperationID
			close(barrier.release)
			got := <-done
			if fail {
				if !errors.As(got.err, &pending) || pending.OperationID != operation || got.result.Accepted.OperationID != "" {
					t.Fatalf("entered failure was not retained as uncertain: %+v %v", got.result, got.err)
				}
				if _, _, err := dispatch.RecordWorkDecision(context.Background(), seam.SendCommand{}, seam.Accepted{}, seam.OutcomeFailed); !errors.As(err, &pending) {
					t.Fatalf("entered failure became a refusal: %v", err)
				}
				retry, err := s.NewWorkDispatch(producer, dispatch.owner, dispatch.command)
				if err != nil {
					t.Fatal(err)
				}
				recovered, err := authority.SendWork(context.Background(), retry, sink)
				if err != nil || recovered.Accepted.OperationID != operation {
					t.Fatalf("same operation was not reconciled: %+v %v", recovered, err)
				}
				select {
				case result := <-sink.results:
					if result.Outcome != seam.OutcomeCancelled || result.OperationID != operation || result.Error == nil || result.Error.UnderlyingCause.Message != string(seam.WorkStopParent) {
						t.Fatalf("wrong recovered cancellation result: %+v", result)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("reconciled operation did not produce its terminal result")
				}
			} else {
				if got.err != nil || got.result.Accepted.OperationID != operation {
					t.Fatalf("exact admission did not finish: %+v %v", got.result, got.err)
				}
				select {
				case result := <-sink.results:
					if result.Outcome != seam.OutcomeCancelled || result.OperationID != operation || result.Error == nil || result.Error.UnderlyingCause.Message != string(seam.WorkStopParent) {
						t.Fatalf("wrong cancellation result: %+v", result)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("cancelled operation did not produce its terminal result")
				}
			}
			if adapter.calls.Load() != 0 {
				t.Fatalf("provider was called %d times", adapter.calls.Load())
			}
		})
	}
}
