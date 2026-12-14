package dag

import (
	"testing"
)

func changeRetryParentStanding(t *testing.T, f *retryFixture) {
	t.Helper()
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		r.Parent.StandingAgentID = "replacement-agent"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.logs.Reset()
}

func TestStopProducerOpensAfterParentAgentMetadataChanges(t *testing.T) {
	f := newRetryFixture(t)
	changeRetryParentStanding(t, f)

	producer, _, err := f.s.OpenStopProducer(f.ctx, f.ctx, f.run)
	if err != nil || producer == nil {
		t.Fatalf("stop producer did not open: producer=%v err=%v", producer, err)
	}
}

func TestReconcileRouteSettlesAfterParentAgentMetadataChanges(t *testing.T) {
	f := newRetryFixture(t)
	changeRetryParentStanding(t, f)

	if err := f.s.Reconcile(f.ctx, f.run); err != nil {
		t.Fatalf("reconcile refused after parent metadata changed: %v", err)
	}
}
