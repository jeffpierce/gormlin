package dag

import (
	"strings"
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
	if text := f.logs.String(); !strings.Contains(text, "cause=parent_standing_agent_changed") ||
		!strings.Contains(text, "action=stop") || !strings.Contains(text, "receipt=true") ||
		!strings.Contains(text, "DAG maintenance producer opened with parent scope disagreement") {
		t.Fatalf("stop scope disagreement was not logged: %s", text)
	}
}

func TestMaintenanceProducerDoesNotLogMatchingParentScopeOnIdlePasses(t *testing.T) {
	f := newRetryFixture(t)
	for range 5 {
		if err := f.s.Reconcile(f.ctx, f.run); err != nil {
			t.Fatalf("idle reconcile pass: %v", err)
		}
	}
	if text := f.logs.String(); strings.Contains(text, "DAG maintenance producer opened") {
		t.Fatalf("matching parent scope produced maintenance log noise: %s", text)
	}
}

func TestReconcileRouteSettlesAfterParentAgentMetadataChanges(t *testing.T) {
	f := newRetryFixture(t)
	changeRetryParentStanding(t, f)

	if err := f.s.Reconcile(f.ctx, f.run); err != nil {
		t.Fatalf("reconcile refused after parent metadata changed: %v", err)
	}
	if text := f.logs.String(); !strings.Contains(text, "cause=parent_standing_agent_changed") ||
		!strings.Contains(text, "action=reconcile") || !strings.Contains(text, "receipt=true") ||
		!strings.Contains(text, "DAG maintenance producer opened with parent scope disagreement") {
		t.Fatalf("reconcile scope disagreement was not logged: %s", text)
	}

}
