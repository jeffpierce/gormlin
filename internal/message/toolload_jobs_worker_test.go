package message

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobsTaskWorkerStartsWithDAGToolAndOrdinaryChatDoesNot(t *testing.T) {
	a := &Authority{log: slog.Default()}
	defs := []seam.ToolDefinition{
		{Name: "fs"}, {Name: "palace"}, {Name: "exec"},
		{Name: "dag"}, {Name: "browser"},
	}
	workerOrigin := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
		OriginKind: "child", Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind},
	}}
	workerSet := a.newToolLoad(&opState{}, defs, workerOrigin)
	if workerSet == nil || workerSet.IsDeferred("dag") {
		t.Fatal("Jobs task worker's first tool set deferred dag")
	}
	if reasons := workerSet.InitialLoadReasons(); reasons["dag"] != "jobs_task_worker" {
		t.Fatalf("initial load reason for dag = %q", reasons["dag"])
	}

	ordinarySet := a.newToolLoad(&opState{}, defs, nil)
	if ordinarySet == nil || !ordinarySet.IsDeferred("dag") || ordinarySet.IsLoaded("dag") {
		t.Fatal("ordinary chat did not leave dag deferred and unloaded")
	}

	turn := (&dispatchJob{hostDefinitions: defs, toolLoad: workerSet}).deferredToolsTurn()
	if len(turn.InitiallyLoaded) != 1 || turn.InitiallyLoaded[0] != "dag" || turn.InitialLoadReasons["dag"] != "jobs_task_worker" {
		t.Fatalf("per-turn tool receipt did not preserve initial dag load: %+v", turn)
	}
}

// A foreground exec result names jobs action=output as the way to the output
// it leaves out, so jobs is advertised from the first request wherever exec
// is admitted, with its reason in the turn receipt; without exec it stays
// deferred.
func TestExecOperationStartsWithJobsLoaded(t *testing.T) {
	a := &Authority{log: slog.Default()}
	withExec := []seam.ToolDefinition{{Name: "fs"}, {Name: "exec"}, {Name: "jobs"}, {Name: "mcp"}}
	set := a.newToolLoad(&opState{}, withExec, nil)
	if set == nil || set.IsDeferred("jobs") || set.InitialLoadReasons()["jobs"] != "exec_output_route" {
		t.Fatalf("exec operation deferred jobs (reasons %v)", set.InitialLoadReasons())
	}
	if !set.IsDeferred("mcp") {
		t.Fatal("mcp was loaded too")
	}
	withoutExec := []seam.ToolDefinition{{Name: "fs"}, {Name: "jobs"}, {Name: "mcp"}}
	if set := a.newToolLoad(&opState{}, withoutExec, nil); set == nil || !set.IsDeferred("jobs") {
		t.Fatal("jobs was loaded without exec")
	}
}
