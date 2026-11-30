package dag

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

func TestPersistentRemovalFailureRetriesLaterDuringHostLifetime(t *testing.T) {
	f := newCleanupFixture(t, "later-retry-run", "failed", "active")
	lifetime, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.store.lifetime, f.store.cleanupRetryDelay = lifetime, 10*time.Millisecond
	var tries atomic.Int32
	f.store.removeWorktree = func(ctx context.Context, log *slog.Logger, repo, path string) error {
		if tries.Add(1) <= 3 {
			return errors.New("simulated Windows sharing violation")
		}
		return gitworktree.Remove(ctx, log, repo, path)
	}
	if err := f.store.cleanupTerminalRun(lifetime, "later-retry-run"); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		run, err := f.store.copyRun("later-retry-run")
		if err != nil {
			t.Fatal(err)
		}
		if run.task("task1").Attempts[0].Worktree.State == "removed" {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("later cleanup did not remove worktree after %d tries", tries.Load())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if f.hasPath() || tries.Load() != 4 {
		t.Fatalf("path_exists=%v tries=%d", f.hasPath(), tries.Load())
	}
}
