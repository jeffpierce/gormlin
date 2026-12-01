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
