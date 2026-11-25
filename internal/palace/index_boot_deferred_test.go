package palace

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

// The deferred constructor leaves the boot scan to the caller: a run a previous owner
// left live stays as saved until RecoverAtBoot, which settles it and logs its timings.
func TestDeferredIndexServiceRecoversAtBootNotAtConstruction(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	store, err := Open(ctx, t.TempDir(), "prime", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("prime")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns["run"] = indexRun{RunID: "run", CommandID: "start", Database: "prime", Archive: "active", Mode: "missing",
		State: indexStateRunning, Attempt: 1, Revision: 1, Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	store.engines["prime"] = candidate
	err = store.saveSnapshotLocked("prime")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	state := func() string {
		store.mu.Lock()
		defer store.mu.Unlock()
		engine, err := store.readExistingEngineLocked("prime")
		if err != nil {
			t.Fatal(err)
		}
		return engine.IndexRuns["run"].State
	}

	owner := NewIndexServiceDeferred(ctx, store)
	t.Cleanup(func() { _ = owner.Close() })
	if got := state(); got != indexStateRunning {
		t.Fatalf("run state after deferred construction = %q, want %q (the scan must wait for RecoverAtBoot)", got, indexStateRunning)
	}
	store.mu.RLock()
	attached := store.autoIndex == owner
	store.mu.RUnlock()
	if !attached {
		t.Fatal("deferred service is not attached: a save before RecoverAtBoot would not wake automatic embedding")
	}
	logs.Reset()
	owner.RecoverAtBoot()
	if got := state(); got != indexStateInterrupted {
		t.Fatalf("run state after RecoverAtBoot = %q, want %q", got, indexStateInterrupted)
	}
	if !strings.Contains(logs.String(), "palace index boot recovery done") || !strings.Contains(logs.String(), "reconcile_ms") {
		t.Fatalf("RecoverAtBoot left no timing line: %s", logs.String())
	}
}
