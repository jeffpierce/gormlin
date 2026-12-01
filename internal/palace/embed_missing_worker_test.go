package palace

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestIndexWorkerSettlesMissingMemoryAsDeleted(t *testing.T) {
	store, _ := openUnitStore(t)
	saved, err := store.MutateMemory(writerCtx(primeAgent), saveMutation("save-index-target"))
	if err != nil {
		t.Fatal(err)
	}
	updatedAt := saved.Memory.UpdatedAt
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	delete(candidate.Memories, saved.Memory.ID)
	candidate.IndexRuns["deleted-target"] = indexRun{RunID: "deleted-target", CommandID: "start-deleted-target", Database: "main",
		Archive: "active", Mode: "all", State: indexStateQueued, Sequence: 1, Attempt: 1, Revision: 1,
		CreatedAt: indexNow(), UpdatedAt: indexNow(), Total: 1, Pending: 1,
		Targets: map[int64]indexTarget{saved.Memory.ID: {MemoryID: saved.Memory.ID, UpdatedAt: updatedAt}}, Issues: map[int64]indexIssue{}}
	store.engines["main"] = candidate
	err = store.saveSnapshotLocked("main")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	owner := NewIndexServiceDeferred(context.Background(), store)
	t.Cleanup(func() { _ = owner.Close() })
	runWorkerNow(owner, "deleted-target", 1)
	settled, err := owner.loadRun("main", "deleted-target")
	if err != nil {
		t.Fatal(err)
	}
	if settled.State != indexStateCompleted || settled.Deleted != 1 || settled.Failed != 0 || settled.Targets[saved.Memory.ID].State != "deleted" {
		t.Fatalf("deleted target settled as %+v; want completed with one deleted target and no failures", settled)
	}
}

func TestAutoEmbedSettlesMissingMemoryAsSuperseded(t *testing.T) {
	store, _ := openUnitStore(t)
	saved, err := store.MutateMemory(writerCtx(primeAgent), saveMutation("save-auto-target"))
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	delete(candidate.Memories, saved.Memory.ID)
	store.engines["main"] = candidate
	err = store.saveSnapshotLocked("main")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	owner := NewIndexServiceDeferred(context.Background(), store)
	t.Cleanup(func() { _ = owner.Close() })
	owner.wg.Add(1)
	owner.runAuto("main")
	state, cause := autoEmbedState(store, saved.Memory.ID)
	if state != "superseded" || cause != "memory_deleted" {
		t.Fatalf("deleted memory auto-embed settled as %s/%s; want superseded/memory_deleted", state, cause)
	}
}

func TestIndexMemoryMissingRequiresTypedNotFoundCause(t *testing.T) {
	err := memoryNotFoundWithCause("main", 1, "memory_missing")
	if !indexMemoryMissing(err) {
		t.Fatalf("typed memory-not-found error was not recognized: %v", err)
	}
	if indexMemoryMissing(indexError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "invalid", "invalid_read")) {
		t.Fatal("unrelated protocol error was recognized as deleted memory")
	}
}
