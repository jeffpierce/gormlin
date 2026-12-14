package dag

import (
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A failed local Git add remains an entered, unconfirmed effect. A second
// admission for that task must be refused before another Git call can start.
func TestAdmissionRetainsOriginalFailedGitAttempt(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	repo := t.TempDir()
	cmd := exec.Command(git, "init", "--quiet", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("local git init: %v: %s", err, out)
	}
	h, err := openDAGTestHomes(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s := &Store{homes: h, log: slog.New(slog.DiscardHandler)}
	action, err := s.beginPreparedAdmission(ctx, "run", "task", "attempt", "command")
	if err != nil {
		t.Fatal(err)
	}
	base := &gitworktree.Base{Repo: repo, Ref: "refs/heads/main", Commit: strings.Repeat("0", 40)}
	run := &runDoc{RunID: "run", Isolation: "worktree", WorktreeBase: base,
		Workspace: &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: repo}}}
	task := &taskDoc{ID: "task", Key: "fixture"}
	run.Tasks = []*taskDoc{task}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{run.RunID: run}}
	_, err = s.provisionWorktree(ctx, run, task, 1, action)
	var addFailure seam.TypedError
	if !errors.As(err, &addFailure) || addFailure.UnderlyingCause.Type != "worktree_add" {
		t.Fatalf("expected the real Git worktree add to fail: %v", err)
	}
	action.finish()
	identity := action.gitIdentity
	worktreeRoot, err := gitworktree.RootFor(h.Files.Root())
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(worktreeRoot, "run", "fixture-task-a1")
	if !action.held || !action.worktreeEntered || identity.repo != repo || identity.ref != base.Ref ||
		identity.commit != base.Commit || identity.path != wantPath || identity.branch != "gormlin/run/fixture-task-a1" {
		t.Fatalf("original Git identity not retained: %+v", identity)
	}
	_, err = s.beginPreparedAdmission(ctx, "run", "task", "replacement", "replacement-command")
	var refusal seam.TypedError
	if !errors.As(err, &refusal) || refusal.UnderlyingCause.Type != "admission_busy" {
		t.Fatalf("same-task retry was not refused before provisioning: %v", err)
	}
	if err = s.RecoverAdmissions(ctx, run.RunID); err != nil {
		t.Fatalf("a held workspace blocked recovery of the run: %v", err)
	}
	_, err = s.beginPreparedAdmission(ctx, "run", "task", "new", "new-command")
	if !taskAdmissionBusy(err) {
		t.Fatalf("recovery allowed a second workspace for the same task: %v", err)
	}
	drain := s.BeginAdmissionDrain()
	select {
	case <-drain:
		t.Fatal("unconfirmed Git effect drained")
	default:
	}
	if err = h.Jobs.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("original Jobs use not held: %v", err)
	}
	// Test-only cleanup; no production recovery or absence of effects inferred.
	preparedAdmissions.Lock()
	delete(preparedAdmissions.items, action.key)
	preparedAdmissions.gitBytes -= action.gitBytes
	preparedAdmissions.Unlock()
	action.use.finish()
	select {
	case <-drain:
	case <-time.After(5 * time.Second):
		t.Fatal("test use did not drain")
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
}
