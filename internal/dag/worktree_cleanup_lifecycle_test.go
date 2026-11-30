package dag

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTaskLevelReviewHoldProtectsCompletedAttempt(t *testing.T) {
	f := newCleanupFixture(t, "held-task-run", "failed", "active")
	if err := f.store.mutate("held-task-run", func(r *runDoc) error {
		r.Tasks[0].State = "held"
		r.Tasks[0].Attempts[0].State = "completed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.cleanupTerminalRun(context.Background(), "held-task-run"); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatal("task-level held attempt was removed")
	}
}

func TestActiveTaskHoldProtectsTerminalAttempt(t *testing.T) {
	f := newCleanupFixture(t, "active-task-hold-run", "completed", "active")
	if err := f.store.mutate("active-task-hold-run", func(r *runDoc) error {
		r.Holds = append(r.Holds, &holdDoc{ID: "hold", TaskID: "task1", AttemptID: "attempt1", State: holdOpen})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.cleanupTerminalRun(context.Background(), "active-task-hold-run"); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() || !strings.Contains(f.logText.String(), "cause=active_task_hold") {
		t.Fatalf("active task-hold worktree was not retained: exists=%v logs=%s", f.hasPath(), f.logText.String())
	}
}

func TestOfferFailedAttemptIsCleaned(t *testing.T) {
	f := newCleanupFixture(t, "offer-failed-run", "failed", "offer_failed")
	if err := f.store.cleanupTerminalRun(context.Background(), "offer-failed-run"); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		t.Fatal("offer_failed worktree remains")
	}
}

func TestDirtyOfferFailedAttemptIsRetainedWithRecord(t *testing.T) {
	f := newCleanupFixture(t, "dirty-offer-failed-run", "failed", "offer_failed")
	cleanupWrite(t, filepath.Join(f.worktree.Path, "untracked.go"), "package retained\n")
	if err := f.store.cleanupTerminalRun(context.Background(), "dirty-offer-failed-run"); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatal("dirty offer_failed checkout was removed")
	}
	run, err := f.store.copyRun("dirty-offer-failed-run")
	if err != nil {
		t.Fatal(err)
	}
	record := run.task("task1").Attempts[0].Worktree.Cleanup
	if record == nil || record.Cause != cleanupDirtyCause || record.UncommittedPaths != 1 {
		t.Fatalf("dirty offer_failed record=%+v", record)
	}
}

type cleanupWorktreeOfferer struct {
	path  string
	calls int
}

func (o *cleanupWorktreeOfferer) OfferWorktree(_ context.Context, offer seam.WorktreeOffer) (seam.OpaqueID, error) {
	o.calls++
	if offer.Worktree.Path != o.path {
		return "", errors.New("offer received the wrong worktree")
	}
	return "proposal", nil
}

func TestStartupSweepOffersCompletedActiveAttemptBeforeCleanup(t *testing.T) {
	f := newCleanupFixture(t, "startup-offer-run", "completed", "active")
	if err := f.store.mutate("startup-offer-run", func(r *runDoc) error {
		r.Tasks[0].Attempts[0].Admission = &seam.ChildAdmission{Child: seam.ConversationCoordinate{StandingAgentID: "agent"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	offerer := &cleanupWorktreeOfferer{path: f.worktree.Path}
	f.store.SetWorktreeOfferer(offerer)
	f.store.SetWorktreeCleanupReview(cleanupReviewGate(false))
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if offerer.calls != 1 || !f.hasPath() {
		t.Fatalf("offer_calls=%d path_exists=%v logs=%s", offerer.calls, f.hasPath(), f.logText.String())
	}
	run, err := f.store.copyRun("startup-offer-run")
	if err != nil {
		t.Fatal(err)
	}
	worktree := run.task("task1").Attempts[0].Worktree
	if worktree.State != "offered" || worktree.ProposalID != "proposal" {
		t.Fatalf("startup offer state=%s proposal=%s", worktree.State, worktree.ProposalID)
	}
}

func TestTaskHoldPreventsInheritedWorktreeDiscardDuringOfferPass(t *testing.T) {
	f := newCleanupFixture(t, "held-offer-run", "completed", "active")
	offerer := &cleanupWorktreeOfferer{path: f.worktree.Path}
	f.store.SetWorktreeOfferer(offerer)
	if err := f.store.mutate("held-offer-run", func(r *runDoc) error {
		r.Tasks[0].State = "held"
		r.Tasks[0].Attempts[0].Worktree.StartCommit = f.base.Commit
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.offerFinishedWorktrees(context.Background(), "held-offer-run"); err != nil {
		t.Fatal(err)
	}
	if offerer.calls != 0 || !f.hasPath() {
		t.Fatalf("offer_calls=%d path_exists=%v", offerer.calls, f.hasPath())
	}
}

type cleanupReviewGate bool

func (g cleanupReviewGate) CanCleanupWorktree(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, string) (bool, error) {
	return bool(g), nil
}

func TestUnreleasedReviewProposalProtectsCheckout(t *testing.T) {
	f := newCleanupFixture(t, "proposal-live-run", "failed", "offered")
	if err := f.store.mutate("proposal-live-run", func(r *runDoc) error { r.Tasks[0].Attempts[0].Worktree.ProposalID = "proposal"; return nil }); err != nil {
		t.Fatal(err)
	}
	f.store.SetWorktreeCleanupReview(cleanupReviewGate(false))
	if err := f.store.cleanupTerminalRun(context.Background(), "proposal-live-run"); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatal("unreleased proposal checkout was removed")
	}
}

func TestActiveCommandJobWorkingInsideCheckoutProtectsIt(t *testing.T) {
	f := newCleanupFixture(t, "job-live-run", "failed", "active")
	f.store.SetCommandJobActivityReader(cleanupActivityReader{jobs: []seam.CommandJobActivity{{WorkingDirectory: filepath.Join(f.worktree.Path, "subdir")}}})
	if err := f.store.cleanupTerminalRun(context.Background(), "job-live-run"); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatal("checkout with a live background command was removed")
	}
}

// cleanupActivityReader is the command-admission authority as the sweep sees
// it. A plain read reports nothing: the sweep must decide from the snapshot it
// takes while holding the fence. fences records every fence taken and whether it
// is still held, so tests can assert what the removal ran under.
type cleanupActivityReader struct {
	jobs    []seam.CommandJobActivity
	err     error
	fences  *cleanupFences
	onFence func() // runs as the fence is taken, where a racing writer would land
}

type cleanupFences struct {
	mu       sync.Mutex
	acquired []string
	held     int
}

func (f *cleanupFences) heldNow() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.held
}

func (r cleanupActivityReader) ReadActiveCommandJobs(context.Context) (seam.CommandJobActivitySnapshot, error) {
	return seam.CommandJobActivitySnapshot{Available: true}, r.err
}

func (r cleanupActivityReader) FenceCommandWorkdir(_ context.Context, path string) (seam.CommandJobActivitySnapshot, func(), error) {
	if r.err != nil {
		return seam.CommandJobActivitySnapshot{}, func() {}, r.err
	}
	if r.fences != nil {
		r.fences.mu.Lock()
		r.fences.acquired, r.fences.held = append(r.fences.acquired, path), r.fences.held+1
		r.fences.mu.Unlock()
	}
	if r.onFence != nil {
		r.onFence()
	}
	return seam.CommandJobActivitySnapshot{Jobs: r.jobs, Available: true}, func() {
		if r.fences != nil {
			r.fences.mu.Lock()
			r.fences.held--
			r.fences.mu.Unlock()
		}
	}, nil
}

func TestDifferentRegistrationAtRecordedPathIsRetained(t *testing.T) {
	f := newCleanupFixture(t, "wrong-registration-run", "failed", "active")
	if err := os.Rename(f.worktree.Path, f.worktree.Path+"-moved"); err != nil {
		t.Fatal(err)
	}
	cleanupGit(t, f.repo, "worktree", "prune")
	if _, err := gitworktree.Create(context.Background(), slog.Default(), f.base, f.worktree.Path, "manual/replacement"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.cleanupTerminalRun(context.Background(), "wrong-registration-run"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.worktree.Path); err != nil {
		t.Fatal("replacement checkout was deleted")
	}
	run, err := f.store.copyRun("wrong-registration-run")
	if err != nil {
		t.Fatal(err)
	}
	if got := run.Tasks[0].Attempts[0].Worktree.Cleanup; got != nil || !strings.Contains(f.logText.String(), "cause=registered_branch_changed") {
		t.Fatalf("replacement was not safely retained: record=%+v logs=%s", got, f.logText.String())
	}
}
