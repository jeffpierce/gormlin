package dag

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeRetryHostActorSurvivesMutationAndSnapshot(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	operator := true
	worker := &seam.DAGWorkerIdentity{
		OperationID: "worker-operation", ToolCallID: "worker-call",
		ConfigRevision: seam.ConfigRevisionString("original"),
		Origin:         seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{HostID: "worker-host"}}, InboxOperator: &operator, Work: &seam.AcceptedWorkOrigin{WorkOriginID: "worker-origin"}},
	}
	recovery := &seam.WorkerRecoveryInvocation{
		Actor: seam.LiveControlActor{DAG: worker, Origin: seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{HostID: "actor-host"}}}},
		Call:  seam.ToolCall{Name: "worker_recovery", Arguments: []byte(`{"action":"retry"}`)},
	}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now(), Tasks: []*taskDoc{{ID: "task", Attempts: []*attemptDoc{
		{ID: "attempt", ConfigRevision: 1, NativeRetry: &seam.DAGNativeAbandonRetryReceipt{Recovery: recovery}, OrdinaryRetry: &seam.DAGOrdinaryOrphanRetryReceipt{SourceAttemptID: "prior"}},
		{ID: "second", ConfigRevision: 1, NativeRetry: &seam.DAGNativeAbandonRetryReceipt{Recovery: recovery}},
	}}}}
	s := &Store{homes: h, log: slog.Default()}
	if err := s.persist(run); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
	if err := s.mutate("run", func(r *runDoc) error { r.State = "held"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.read("run", func(r *runDoc) error {
		first := r.Tasks[0].Attempts[0].NativeRetry.Recovery.Actor.DAG
		second := r.Tasks[0].Attempts[1].NativeRetry.Recovery.Actor.DAG
		if first == worker || first != second {
			t.Fatal("mutation did not preserve the shared actor identity independently of its source")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The successful mutation must not keep mutable aliases to its source.
	worker.OperationID = "changed-source"
	worker.Origin.Work.WorkOriginID = "changed-source"
	operator = false
	recovery.Actor.Origin.Endpoint.HostID = "changed-source"
	recovery.Call.Arguments[2] = 'X'
	var snapshot seam.DAGAttemptSnapshot
	read := func() error {
		return s.read("run", func(r *runDoc) error {
			var err error
			snapshot, err = attemptSnapshot(r.Tasks[0].Attempts[0])
			return err
		})
	}
	if err := read(); err != nil {
		t.Fatal(err)
	}
	assertNativeRetryActor(t, snapshot)
	// A caller modifying its snapshot must not mutate the live run either.
	snapshot.NativeAbandonRetry.Recovery.Actor.DAG.OperationID = "changed-snapshot"
	snapshot.NativeAbandonRetry.Recovery.Actor.DAG.Origin.Work.WorkOriginID = "changed-snapshot"
	*snapshot.NativeAbandonRetry.Recovery.Actor.DAG.Origin.InboxOperator = false
	snapshot.NativeAbandonRetry.Recovery.Actor.Origin.Endpoint.HostID = "changed-snapshot"
	snapshot.NativeAbandonRetry.Recovery.Call.Arguments[2] = 'X'
	snapshot.OrdinaryOrphanRetry.SourceAttemptID = "changed-snapshot"
	if err := read(); err != nil {
		t.Fatal(err)
	}
	assertNativeRetryActor(t, snapshot)
	admissionCopy, err := s.copyRun("run")
	if err != nil {
		t.Fatal(err)
	}
	copiedActor := admissionCopy.Tasks[0].Attempts[0].NativeRetry.Recovery.Actor.DAG
	if copiedActor == nil || copiedActor.OperationID != "worker-operation" || copiedActor.Origin.Work == nil || copiedActor.Origin.Work.WorkOriginID != "worker-origin" {
		t.Fatal("admission copy lost the native retry actor")
	}
	copiedActor.OperationID = "changed-admission-copy"
	if err := s.mutate("run", func(r *runDoc) error { r.State = "running"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := read(); err != nil {
		t.Fatal(err)
	}
	assertNativeRetryActor(t, snapshot)
}

func assertNativeRetryActor(t *testing.T, snapshot seam.DAGAttemptSnapshot) {
	t.Helper()
	if snapshot.NativeAbandonRetry == nil || snapshot.NativeAbandonRetry.Recovery == nil || snapshot.NativeAbandonRetry.Recovery.Actor.DAG == nil || snapshot.OrdinaryOrphanRetry == nil {
		t.Fatal("retry snapshot lost its original receipts or actor")
	}
	recovery := snapshot.NativeAbandonRetry.Recovery
	worker := recovery.Actor.DAG
	if worker.OperationID != "worker-operation" || worker.ToolCallID != "worker-call" || worker.ConfigRevision.String() != "original" || worker.Origin.Endpoint.HostID != "worker-host" || worker.Origin.Work == nil || worker.Origin.Work.WorkOriginID != "worker-origin" || worker.Origin.InboxOperator == nil || !*worker.Origin.InboxOperator || recovery.Actor.Origin.Endpoint.HostID != "actor-host" || string(recovery.Call.Arguments) != `{"action":"retry"}` || snapshot.OrdinaryOrphanRetry.SourceAttemptID != "prior" {
		t.Fatal("retry snapshot did not preserve the independent original host identity")
	}
}
