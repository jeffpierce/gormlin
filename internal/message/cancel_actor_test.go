package message

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// causeRecorder keeps the cause the turn's result is classified from: the
// text a parent reads as cause_message.
type causeRecorder struct {
	seam.OutcomeClassifier
	got chan string
}

func (r causeRecorder) Classify(ctx context.Context, e seam.ClassificationEvidence) seam.TypedError {
	if e.Cause != nil {
		select {
		case r.got <- e.Cause.Message:
		default:
		}
	}
	return r.OutcomeClassifier.Classify(ctx, e)
}

// gormlin_bugs:349: a DAG task Prime cancelled came back to its parent as
// "operator stopped the turn". The stop now carries its actor into the
// turn's result; only the operator's own Stop says "operator".
func TestCancelNamesItsActorInTheTurnResult(t *testing.T) {
	for _, c := range []struct {
		name, actor, via, want, reject string
	}{
		{"dag_stop", "dag_run:r-1", "dag.stop_delivery.background", "cancelled by dag_run:r-1 via dag.stop_delivery.background", "operator"},
		{"operator_stop", seam.CancelActorOperator, "message.cancel", string(CancellationCauseOperatorStop), "unattributed"},
		{"nobody_named", "", "", "cancelled by unattributed", "operator"},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := newFakeStore()
			entered := make(chan struct{})
			adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(ctx context.Context, _ seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
				close(entered)
				<-ctx.Done()
				return seam.DispatchOutcome{}, ctx.Err()
			}}
			done := make(chan seam.OpaqueID, 1)
			a := newTestAuthority(t, store, adapter, &fakeResolver{}, func(id seam.OpaqueID) { done <- id })
			recorder := causeRecorder{OutcomeClassifier: a.classifier, got: make(chan string, 1)}
			a.classifier = recorder
			store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
			sink := &fakeSink{}
			accepted, err := a.Send(context.Background(), newTestCommand("conversation", "head", 1), sink)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("dispatch did not start")
			}
			ctx := context.Background()
			if c.actor != "" {
				ctx = seam.WithCancelActor(ctx, c.actor, c.via)
			}
			if _, err := a.Cancel(ctx, accepted.OperationID); err != nil {
				t.Fatal(err)
			}
			waitTerminal(t, done)
			_, _, results, _ := sink.snapshot()
			if len(results) != 1 || results[0].Outcome != seam.OutcomeCancelled {
				t.Fatalf("results = %+v", results)
			}
			var got string
			select {
			case got = <-recorder.got:
			default:
				t.Fatal("the cancelled turn was classified without a cause")
			}
			if !strings.Contains(got, c.want) || strings.Contains(got, c.reject) {
				t.Fatalf("cause_message = %q, want %q and not %q", got, c.want, c.reject)
			}
		})
	}
}
