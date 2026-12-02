package dag

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type cleanupFixture struct {
	homes    *homes.Homes
	store    *Store
	repo     string
	base     gitworktree.Base
	worktree gitworktree.Worktree
	logText  *strings.Builder
}

func newCleanupFixture(t *testing.T, runID, taskState, worktreeState string) *cleanupFixture {
	t.Helper()
	ctx := context.Background()
	logText := &strings.Builder{}
	logger := slog.New(slog.NewTextHandler(logText, &slog.HandlerOptions{Level: slog.LevelInfo}))
	h, err := homes.Open(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	cleanupGit(t, repo, "init", "--quiet", "-b", "main")
	cleanupWrite(t, filepath.Join(repo, "base.txt"), "base\n")
	cleanupGit(t, repo, "add", "--", "base.txt")
	cleanupGit(t, repo, "-c", "user.name=worker", "-c", "user.email=worker@example.invalid", "commit", "--quiet", "-m", "base")
	base, found, err := gitworktree.Inspect(ctx, logger, repo)
	if err != nil || !found {
		t.Fatalf("inspect base: found=%v err=%v", found, err)
	}
	root, err := gitworktree.RootFor(h.Files.Root())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, runID, "task-a1")
	branch := "gormlin/" + runID + "/task-a1"
	wt, err := gitworktree.Create(ctx, logger, base, path, branch)
	if err != nil {
		t.Fatal(err)
	}
	if taskState == "completed" {
		cleanupWrite(t, filepath.Join(path, "change.txt"), "committed\n")
		cleanupGit(t, path, "add", "--", "change.txt")
		cleanupGit(t, path, "-c", "user.name=worker", "-c", "user.email=worker@example.invalid", "commit", "--quiet", "-m", "change")
	}
	attempt := &attemptDoc{ID: "attempt1", State: taskState, ConfigRevision: 1, Worktree: &worktreeDoc{Path: wt.Path, Branch: wt.Branch, State: worktreeState}}
	run := &runDoc{RunID: seam.OpaqueID(runID), State: taskState, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Isolation: "worktree", WorktreeBase: &base,
		Tasks: []*taskDoc{{ID: "task1", Key: "task", State: taskState, Current: "attempt1", Attempts: []*attemptDoc{attempt}}}}
	body, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: runID, Kind: kindDAG, State: jobfiles.StateDone, CreatedAt: time.Now().UTC(), Body: body}); err != nil {
		t.Fatal(err)
	}
	store := &Store{homes: h, log: logger}
	store.SetWorktreeCleanupReview(cleanupReviewGate(true))
	store.SetCommandJobActivityReader(cleanupActivityReader{})
	return &cleanupFixture{homes: h, store: store, repo: base.Repo, base: base, worktree: wt, logText: logText}
}

func cleanupWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func cleanupGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *cleanupFixture) hasPath() bool {
	_, err := os.Stat(f.worktree.Path)
	return err == nil
}

func TestUnregisteredHalfRemovedFolderIsKeptAndExplained(t *testing.T) {
	f := newCleanupFixture(t, "half-removed-run", "failed", "active")
	if err := gitworktree.Remove(context.Background(), slog.Default(), f.repo, f.worktree.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.worktree.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	cleanupWrite(t, filepath.Join(f.worktree.Path, "leftover.txt"), "leave for human")
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() || !strings.Contains(f.logText.String(), "DAG startup found unregistered worktree residuals") || !strings.Contains(f.logText.String(), f.worktree.Path) {
		t.Fatalf("half-removed path was not safely retained: exists=%v logs=%s", f.hasPath(), f.logText.String())
	}
}

func TestStartupSweepRetriesWorktreeRemovalWithoutWarningOnRecovery(t *testing.T) {
	f := newCleanupFixture(t, "released-run", "completed", "offered")
	if err := f.store.mutate("released-run", func(r *runDoc) error {
		r.task("task1").Attempts[0].Worktree.ProposalID = "proposal1"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.store.SetWorktreeCleanupReview(cleanupReviewGate(true))
	tries := 0
	f.store.removeWorktree = func(ctx context.Context, log *slog.Logger, repo, path string) error {
		tries++
		if tries == 1 {
			return errors.New("simulated Windows sharing violation")
		}
		return gitworktree.Remove(ctx, log, repo, path)
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tries != 2 || f.hasPath() {
		t.Fatalf("tries=%d path_exists=%v", tries, f.hasPath())
	}
	run, err := f.store.copyRun("released-run")
	if err != nil {
		t.Fatal(err)
	}
	if state := run.task("task1").Attempts[0].Worktree.State; state != "removed" {
		t.Fatalf("released worktree state = %q, want removed", state)
	}
	if strings.Contains(f.logText.String(), "level=WARN") {
		t.Fatalf("transient released-worktree failure emitted a warning: %s", f.logText.String())
	}
}

func TestRunningAndHeldWorktreesAreUntouched(t *testing.T) {
	f := newCleanupFixture(t, "live-run", "running", "active")
	heldPath := filepath.Join(filepath.Dir(f.worktree.Path), "task-held-a1")
	heldBranch := "gormlin/live-run/task-held-a1"
	held, err := gitworktree.Create(context.Background(), slog.Default(), f.base, heldPath, heldBranch)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.mutate("live-run", func(r *runDoc) error {
		r.Tasks[0].Attempts = append(r.Tasks[0].Attempts, &attemptDoc{ID: "held", State: "held", Worktree: &worktreeDoc{Path: held.Path, Branch: held.Branch, State: "active"}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.cleanupTerminalRun(context.Background(), "live-run"); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatal("running/held worktree was removed")
	}
	if _, err := os.Stat(held.Path); err != nil {
		t.Fatal("held worktree was removed")
	}
}

func TestRemovalRetryThatSucceedsDoesNotWarn(t *testing.T) {
	f := newCleanupFixture(t, "retry-run", "failed", "active")
	tries := 0
	f.store.removeWorktree = func(ctx context.Context, log *slog.Logger, repo, path string) error {
		tries++
		if tries == 1 {
			return errors.New("simulated Windows sharing violation")
		}
		return gitworktree.Remove(ctx, log, repo, path)
	}
	if err := f.store.cleanupTerminalRun(context.Background(), "retry-run"); err != nil {
		t.Fatal(err)
	}
	if tries != 2 || f.hasPath() {
		t.Fatalf("tries=%d path_exists=%v", tries, f.hasPath())
	}
	if strings.Contains(f.logText.String(), "level=WARN") {
		t.Fatalf("transient failure emitted a warning: %s", f.logText.String())
	}
}

func TestPersistentRemovalFailureIsErrorOnceAfterThreeTries(t *testing.T) {
	f := newCleanupFixture(t, "persistent-run", "failed", "active")
	tries := 0
	f.store.removeWorktree = func(ctx context.Context, log *slog.Logger, repo, path string) error {
		tries++
		if tries <= 3 {
			return errors.New("simulated Windows sharing violation")
		}
		return gitworktree.Remove(ctx, log, repo, path)
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Prime ruling 2026-12-01 (jeff:215): a checkout that fails to delete is ERROR once, not WARN.
	if tries != 3 || !f.hasPath() || strings.Count(f.logText.String(), "level=ERROR") != 1 || strings.Contains(f.logText.String(), "level=WARN") {
		t.Fatalf("tries=%d path_exists=%v logs=%s", tries, f.hasPath(), f.logText.String())
	}
}

func TestStartupSweepRemovesEndedRunAndLeavesLiveOtherRunAlone(t *testing.T) {
	ended := newCleanupFixture(t, "ended-run", "failed", "active")
	root, err := gitworktree.RootFor(ended.homes.Files.Root())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "other-run", "task-a1")
	branch := "gormlin/other-run/task-a1"
	other, err := gitworktree.Create(context.Background(), slog.Default(), ended.base, path, branch)
	if err != nil {
		t.Fatal(err)
	}
	otherRun := &runDoc{RunID: "other-run", State: "running", CreatedAt: now(), Isolation: "worktree", WorktreeBase: &ended.base,
		Tasks: []*taskDoc{{ID: "task1", Key: "task", State: "running", Current: "attempt1", Attempts: []*attemptDoc{{ID: "attempt1", State: "running", Worktree: &worktreeDoc{Path: other.Path, Branch: other.Branch, State: "active"}}}}}}
	body, err := json.Marshal(otherRun)
	if err != nil {
		t.Fatal(err)
	}
	if err = ended.homes.Jobs.Write(jobfiles.Job{ID: "other-run", Kind: kindDAG, State: jobfiles.StateRunning, CreatedAt: time.Now().UTC(), Body: body}); err != nil {
		t.Fatal(err)
	}
	if err := ended.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ended.hasPath() {
		t.Fatal("startup sweep left the terminal attempt worktree")
	}
	if _, err := os.Stat(other.Path); err != nil {
		t.Fatal("startup sweep touched another run's live worktree")
	}
}

func cleanupCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
