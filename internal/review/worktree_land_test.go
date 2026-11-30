package review

import (
	"context"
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

type worktreeFixture struct {
	t        *testing.T
	ctx      context.Context
	repo     string
	base     gitworktree.Base
	store    *Store
	worktree gitworktree.Worktree
}

func (f *worktreeFixture) git(dir string, args ...string) string {
	f.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *worktreeFixture) write(dir, name, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// newWorktreeFixture builds a real repository with one commit and a worktree
// created the way the DAG creates one for an attempt.
func newWorktreeFixture(t *testing.T) *worktreeFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	log := slog.Default()
	f := &worktreeFixture{t: t, ctx: context.Background(), repo: t.TempDir()}
	f.git(f.repo, "init", "--quiet", "-b", "main")
	f.git(f.repo, "config", "user.name", "Fixture")
	f.git(f.repo, "config", "user.email", "fixture@example.invalid")
	f.git(f.repo, "config", "core.autocrlf", "false")
	f.write(f.repo, "shared.txt", "line one\nline two\n")
	f.git(f.repo, "add", "--", "shared.txt")
	f.git(f.repo, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "base")
	base, found, err := gitworktree.Inspect(f.ctx, log, f.repo)
	if err != nil || !found {
		t.Fatalf("inspect: found=%v err=%v", found, err)
	}
	f.base = base
	f.worktree, err = gitworktree.Create(f.ctx, log, base, filepath.Join(t.TempDir(), "wt"), "gormlin/run1/task1-a1")
	if err != nil {
		t.Fatal(err)
	}
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "run1", Kind: "dag", Title: "run", State: "running", CreatedAt: time.Now().UTC(), Body: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	f.store = NewStore(h, nil, log)
	return f
}

func (f *worktreeFixture) offer() Proposal {
	f.t.Helper()
	id, err := f.store.OfferWorktree(f.ctx, seam.WorktreeOffer{Principal: "p", RunID: "run1", TaskID: "task1", AttemptID: "att1", StandingAgentID: "agent", Intent: "Edit shared",
		Worktree: seam.WorktreeOrigin{Repo: f.base.Repo, BaseRef: f.base.Ref, BaseCommit: f.base.Commit, Path: f.worktree.Path, Branch: f.worktree.Branch}})
	if err != nil || id == "" {
		f.t.Fatalf("offer: id=%q err=%v", id, err)
	}
	p, err := f.store.Read(f.ctx, seam.SurfaceEndpoint{PrincipalID: "p"}, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// land is the host's landing path for a worktree changeset: the approved bytes
// become a commit on the task branch, then settleWorktree merges and cleans up.
func (f *worktreeFixture) land(p Proposal) (LandingReceipt, string, string, string) {
	f.t.Helper()
	receipt, err := LandWithCoAuthors(f.ctx, p, nil, func(LandingReceipt) error { return nil })
	if err != nil {
		f.t.Fatalf("task-branch landing: %v", err)
	}
	state, proposalState, cause := settleWorktree(f.ctx, slog.Default(), p, &receipt)
	return receipt, state, proposalState, cause
}

func TestRemovedWorktreeEditorNoticeNamesRetainedBranchAndCommit(t *testing.T) {
	f := newWorktreeFixture(t)
	cleanupWrite := filepath.Join(f.worktree.Path, "change.txt")
	f.write(f.worktree.Path, "change.txt", "branch content\n")
	f.git(f.worktree.Path, "add", "--", "change.txt")
	f.git(f.worktree.Path, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "change")
	commit := f.git(f.repo, "rev-parse", "refs/heads/"+f.worktree.Branch)
	if err := gitworktree.Remove(f.ctx, nil, f.repo, f.worktree.Path); err != nil {
		t.Fatal(err)
	}
	p := Proposal{Snapshot: Snapshot{Repository: f.worktree.Path, HeadCommit: commit}, Worktree: &seam.WorktreeOrigin{Repo: f.repo, Path: f.worktree.Path, Branch: f.worktree.Branch}}
	message := removedCheckoutNotice(f.ctx, p)
	if !strings.Contains(message, f.worktree.Branch) || !strings.Contains(message, commit) || strings.Contains(message, cleanupWrite) {
		t.Fatalf("notice=%q", message)
	}
}

func TestCleanupGateReadsRetainedProposalReleaseState(t *testing.T) {
	f := newWorktreeFixture(t)
	f.write(f.worktree.Path, "change.txt", "proposed\n")
	f.git(f.worktree.Path, "add", "--", "change.txt")
	f.git(f.worktree.Path, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "change")
	p := f.offer()
	host, err := NewHostWithCoAuthors(f.ctx, f.store, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = host.Load(); err != nil {
		t.Fatal(err)
	}
	origin := *p.Worktree
	allowed, err := f.store.CanCleanupWorktree(f.ctx, p.RunID, p.TaskID, p.AttemptID, p.ID, "p")
	if err != nil || allowed {
		t.Fatalf("proposed release allowed=%v err=%v", allowed, err)
	}
	if err = f.store.book.with(func() error {
		row, e := f.store.book.proposal(string(p.ID), "p")
		if e != nil {
			return e
		}
		f.store.book.move(row, "rejected")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	allowed, err = f.store.CanCleanupWorktree(f.ctx, p.RunID, p.TaskID, p.AttemptID, p.ID, "p")
	if err != nil || !allowed {
		t.Fatalf("rejected release allowed=%v err=%v origin=%+v", allowed, err, origin)
	}
}

func TestWorktreeCreateEditReviewLand(t *testing.T) {
	f := newWorktreeFixture(t)
	f.write(f.worktree.Path, "shared.txt", "line one\nline two\nline three\n")
	f.write(f.worktree.Path, "new.txt", "created by the worker\n")
	p := f.offer()
	if p.Worktree == nil || p.Worktree.Branch != f.worktree.Branch || len(p.Snapshot.Files) != 2 {
		t.Fatalf("offered proposal does not describe the worktree changeset: %+v", p.Worktree)
	}
	if got := f.git(f.repo, "rev-parse", "HEAD"); got != f.base.Commit {
		t.Fatalf("offering moved the base branch: %s", got)
	}
	receipt, state, proposalState, cause := f.land(p)
	if state != "completed" || proposalState != "landed" || cause != "" || receipt.MergeCommit == "" {
		t.Fatalf("landing outcome state=%s proposal=%s cause=%q merge=%q", state, proposalState, cause, receipt.MergeCommit)
	}
	if got := f.git(f.repo, "rev-parse", "HEAD"); got != receipt.MergeCommit {
		t.Fatalf("base branch is at %s, want the merge %s", got, receipt.MergeCommit)
	}
	data, err := os.ReadFile(filepath.Join(f.repo, "new.txt"))
	if err != nil || string(data) != "created by the worker\n" {
		t.Fatalf("base checkout lacks the worker file: %v %q", err, data)
	}
	if _, err := os.Stat(f.worktree.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree was not removed after landing: %v", err)
	}
	if f.git(f.repo, "branch", "--list", f.worktree.Branch) == "" {
		t.Fatal("task branch must stay after the worktree is removed")
	}
}

func TestWorktreeConflictIsTypedAndNothingMerges(t *testing.T) {
	f := newWorktreeFixture(t)
	f.write(f.worktree.Path, "shared.txt", "line one\nworker change\n")
	p := f.offer()
	// The base branch moves on the same line while the worker works.
	f.write(f.repo, "shared.txt", "line one\nbase change\n")
	f.git(f.repo, "add", "--", "shared.txt")
	f.git(f.repo, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "base moves")
	moved := f.git(f.repo, "rev-parse", "HEAD")
	_, state, proposalState, cause := f.land(p)
	if state != "failed" || proposalState != "failed" || !strings.Contains(cause, string(gitworktree.ConflictCode)) || !strings.Contains(cause, "shared.txt") {
		t.Fatalf("conflict outcome state=%s proposal=%s cause=%q", state, proposalState, cause)
	}
	if got := f.git(f.repo, "rev-parse", "HEAD"); got != moved {
		t.Fatalf("a conflicted landing moved the base branch to %s", got)
	}
	if status := f.git(f.repo, "status", "--porcelain"); status != "" {
		t.Fatalf("a conflicted landing left the base checkout dirty: %q", status)
	}
	if _, err := os.Stat(f.worktree.Path); err != nil {
		t.Fatalf("the worktree must stay after a conflict: %v", err)
	}
}

// A worker that commits in its worktree (the 2026-11-03 witness) gets one
// changeset of everything since the run base, committed or not, and landing
// carries it to the base branch with the worker's commits in the history.
func TestWorktreeCommittedWorkReviewLand(t *testing.T) {
	f := newWorktreeFixture(t)
	f.write(f.worktree.Path, "a.txt", "committed by the worker\n")
	f.git(f.worktree.Path, "add", "--", "a.txt")
	f.git(f.worktree.Path, "rm", "--quiet", "--", "shared.txt")
	f.git(f.worktree.Path, "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "add a.txt, delete shared.txt")
	workerCommit := f.git(f.worktree.Path, "rev-parse", "HEAD")
	f.write(f.worktree.Path, "b.txt", "left uncommitted\n")
	p := f.offer()
	if p.Snapshot.BaseCommit != f.base.Commit || p.Snapshot.HeadCommit != workerCommit {
		t.Fatalf("snapshot base=%s head=%s, want base %s head %s", p.Snapshot.BaseCommit, p.Snapshot.HeadCommit, f.base.Commit, workerCommit)
	}
	disposition := map[string]string{}
	for _, file := range project(p).Files {
		disposition[file.Path] = string(file.Disposition)
	}
	if len(disposition) != 3 || disposition["a.txt"] != "added" || disposition["b.txt"] != "added" || disposition["shared.txt"] != "deleted" {
		t.Fatalf("changeset files %v, want a.txt and b.txt added, shared.txt deleted", disposition)
	}
	receipt, err := LandWithCoAuthors(f.ctx, p, nil, func(LandingReceipt) error { return nil })
	if err != nil {
		t.Fatalf("task-branch landing: %v", err)
	}
	if observed, err := ObserveLanding(f.ctx, p, receipt); err != nil || observed.State != "merge_available" {
		t.Fatalf("landing observation %+v err=%v", observed, err)
	}
	state, proposalState, cause := settleWorktree(f.ctx, slog.Default(), p, &receipt)
	if state != "completed" || proposalState != "landed" || cause != "" {
		t.Fatalf("landing outcome state=%s proposal=%s cause=%q", state, proposalState, cause)
	}
	f.git(f.repo, "merge-base", "--is-ancestor", workerCommit, "HEAD")
	for name, want := range map[string]string{"a.txt": "committed by the worker\n", "b.txt": "left uncommitted\n"} {
		if data, err := os.ReadFile(filepath.Join(f.repo, name)); err != nil || string(data) != want {
			t.Fatalf("base checkout %s: %v %q", name, err, data)
		}
	}
	if _, err := os.Stat(filepath.Join(f.repo, "shared.txt")); !os.IsNotExist(err) {
		t.Fatalf("the worker's committed deletion did not land: %v", err)
	}
}

// The superseded original is still addressable by its exact ID, so a rejected
// replacement alone must not release the checkout.
func TestSupersededProposalStillBlocksUntilItIsReleased(t *testing.T) {
	f := newWorktreeFixture(t)
	f.write(f.worktree.Path, "change.txt", "attempt change\n")
	f.git(f.worktree.Path, "add", "--", "change.txt")
	f.git(f.worktree.Path, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "change")
	p := f.offer()
	origin := *p.Worktree
	err := f.store.book.with(func() error {
		f.store.book.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal", Proposal: Proposal{
			ID: "replacement", RunID: p.RunID, TaskID: p.TaskID, AttemptID: p.AttemptID, State: "rejected", Worktree: &origin, SupersedesProposalID: p.ID,
		}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := f.store.CanCleanupWorktree(f.ctx, p.RunID, p.TaskID, p.AttemptID, "", "p")
	if err != nil || allowed {
		t.Fatalf("rejected replacement released a checkout whose superseded original is still proposed: allowed=%v err=%v", allowed, err)
	}
	err = f.store.book.with(func() error {
		for _, row := range f.store.book.proposals {
			if row.Proposal.ID == p.ID {
				row.Proposal.State = "rejected"
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	allowed, err = f.store.CanCleanupWorktree(f.ctx, p.RunID, p.TaskID, p.AttemptID, "", "p")
	if err != nil || !allowed {
		t.Fatalf("every proposal released but cleanup still blocked: allowed=%v err=%v", allowed, err)
	}
}
