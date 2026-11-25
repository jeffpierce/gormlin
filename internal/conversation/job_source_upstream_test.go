package conversation

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A command a DAG task's worker runs is stamped with the task's run, task and attempt from the worker's child
// admission, so the jobs-by-run index lists it for the run (the Board's run view and evidence read that list).
// Work the run did not admit (a child the worker spawns) is not stamped; a DAG worker whose admission cannot be
// read is stamped with its run alone and a WARN says why (gormlin_bugs:274).
func TestDAGTaskCommandJobIsListedForItsRun(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	run := p.producerIdentity(seam.DAGRunWorkProducerKind, "run-q1")
	worker, err := createRootWithTitleSource(ctx, "worker-agent", "task a", "manual")
	if err != nil {
		t.Fatal(err)
	}
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: seam.NewOpaqueID(), CommandID: seam.NewOpaqueID(),
		OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Producer: run, ProducerRevision: 1, Source: p.parent, Destination: p.parent,
		Child: worker, Upstream: &seam.UpstreamWorkCoordinate{RunID: "run-q1", TaskID: "task-a", AttemptID: "attempt-1"}, CreatedAt: time.Now().UTC()}
	create := seam.ChildCreateCommand{CommandID: admission.CommandID, ProducerRevision: 1, Source: p.parent, Destination: p.parent,
		ChildStandingAgentID: worker.StandingAgentID, Title: "task a", Input: seam.TextContent("synthetic task"), Upstream: admission.Upstream}
	binding := restartFixtureBinding
	delivery := &seam.WorkExecutionEnroll{WorkOriginID: admission.WorkOriginID, ProducerRevision: 1, ExpectedConfigRevision: 1, ParentBinding: &binding}
	if err = p.s.saveChildOrigin(childOriginRecord{Admission: admission, Command: canonicalChildCommand{ChildCreateCommand: create}, Delivery: delivery}); err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	p.log = slog.New(slog.NewTextHandler(logs, nil))
	p.restart(t, false) // the admission is read back from disk, as after a start of Gormlin

	origin := &seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: worker.ConversationID},
		Work: &seam.AcceptedWorkOrigin{WorkOriginID: admission.WorkOriginID, OriginOperationID: admission.OperationID, OriginKind: "child", Producer: run}}
	up := p.s.jobUpstream(origin, "worker-op")
	if up == nil || up.RunID != "run-q1" || up.TaskID != "task-a" || up.AttemptID != "attempt-1" {
		t.Fatalf("DAG worker command stamped %+v, want run-q1/task-a/attempt-1", up)
	}

	store := jobs.NewStore(p.h, nil)
	admitted, err := store.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{PrincipalID: run.PrincipalID, HostID: "host", Kind: "work",
		ConversationID: worker.ConversationID, StandingAgentID: worker.StandingAgentID, OperationID: "worker-op", ToolCallID: "call-1", Origin: origin, Upstream: up}})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := store.JobsForRun(ctx, "run-q1")
	if err != nil || len(listed) != 1 || listed[0].JobID != admitted.Job.JobID {
		t.Fatalf("JobsForRun(run-q1) = %d jobs, %v; want the worker's command %s", len(listed), err, admitted.Job.JobID)
	}

	spawned := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{WorkOriginID: seam.NewOpaqueID(), OriginKind: "child",
		Producer: p.producerIdentity(seam.MessageWorkProducerKind, "worker-op")}}
	if got := p.s.jobUpstream(spawned, "spawned-op"); got != nil {
		t.Fatalf("a child the worker spawned was stamped %+v; the run did not admit it", got)
	}
	unknown := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{WorkOriginID: seam.NewOpaqueID(), OriginKind: "child", Producer: run}}
	if got := p.s.jobUpstream(unknown, "lost-op"); got == nil || got.RunID != "run-q1" || got.TaskID != "" {
		t.Fatalf("a DAG worker without a readable admission stamped %+v, want run only", got)
	}
	if !strings.Contains(logs.String(), "command job DAG task not known") || !strings.Contains(logs.String(), "cause=child_admission_missing") {
		t.Fatalf("no WARN with its cause for the run-only stamp:\n%s", logs.String())
	}
}
