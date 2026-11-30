package dag

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:103: a dependent's worktree contains its predecessor's commit,
// a dependent that adds nothing offers no duplicate changeset, and one that
// adds work offers everything its branch would merge.
func TestDependentWorktreeStartsFromPredecessor(t *testing.T) {
	f := newOfferFixture(t)
	h, err := openDAGTestHomes(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	f.store.homes = h
	f.run.Workspace = &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: f.repo}}
	f.write("core.txt", "core\n")
	f.git(f.attempt.Worktree.Path, "add", "core.txt")
	f.git(f.attempt.Worktree.Path, "commit", "--quiet", "-m", "core")
	coreTip := f.git(f.attempt.Worktree.Path, "rev-parse", "HEAD")
	f.task.Attempts = []*attemptDoc{f.attempt}
	f.run.Tasks = []*taskDoc{f.task}
	dependent := func(key string) (*taskDoc, *attemptDoc) {
		t.Helper()
		child := &taskDoc{ID: seam.OpaqueID("task-" + key), Key: key, Spec: f.task.Spec, Current: seam.OpaqueID("att-" + key)}
		f.run.Tasks = append(f.run.Tasks, child)
		f.run.Edges = append(f.run.Edges, edgeDoc{Parent: f.task.ID, Child: child.ID})
		wt, err := f.store.provisionWorktree(f.ctx, f.run, child, 1)
		if err != nil {
			t.Fatal(err)
		}
		if wt.StartCommit != coreTip || f.git(wt.Path, "rev-parse", "HEAD") != coreTip {
			t.Fatalf("%s started at %s, want the predecessor tip %s", key, wt.StartCommit, coreTip)
		}
		if _, err := os.Stat(filepath.Join(wt.Path, "core.txt")); err != nil {
			t.Fatalf("%s worktree lacks the predecessor's file: %v", key, err)
		}
		a := &attemptDoc{ID: child.Current, State: "completed", Admission: f.attempt.Admission, Worktree: wt}
		child.Attempts = []*attemptDoc{a}
		return child, a
	}
	reader, ra := dependent("reads")
	if state, proposal, cause := f.store.offerOne(f.ctx, f.run, reader, ra); state != "empty" || proposal != "" || cause != nil {
		t.Fatalf("inherited-only dependent: state=%s proposal=%q cause=%v", state, proposal, cause)
	}
	if out := f.git(f.repo, "branch", "--list", ra.Worktree.Branch); out != "" {
		t.Fatalf("inherited-only dependent branch kept: %q", out)
	}
	writer, wa := dependent("place")
	if err := os.WriteFile(filepath.Join(wa.Worktree.Path, "place.txt"), []byte("place\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, proposal, cause := f.store.offerOne(f.ctx, f.run, writer, wa)
	if state != "offered" || cause != nil {
		t.Fatalf("dependent with work: state=%s cause=%v", state, cause)
	}
	if paths := strings.Join(f.proposalPaths(proposal), ","); paths != "core.txt,place.txt" {
		t.Fatalf("dependent changeset %s, want core.txt,place.txt (against the run base)", paths)
	}
}

func TestReviewRetryStartsFromItsCommittedTipButPlainRetryKeepsComputedStart(t *testing.T) {
	f := newOfferFixture(t)
	f.write("retry.txt", "committed retry work\n")
	f.git(f.attempt.Worktree.Path, "add", "retry.txt")
	f.git(f.attempt.Worktree.Path, "commit", "--quiet", "-m", "retry work")
	tip := f.git(f.repo, "rev-parse", f.attempt.Worktree.Branch)
	f.task.Attempts = []*attemptDoc{f.attempt}
	f.run.Tasks = []*taskDoc{f.task}
	f.task.Pending = &pendingEscalation{Reasons: "add a case", Ruling: "keep the parser edit"}
	start, _, err := f.store.worktreeStart(f.ctx, f.run, f.task)
	if err != nil || start != tip {
		t.Fatalf("review retry start=%s want %s: %v", start, tip, err)
	}
	prepareRetryWorktreeProvisioning(t, f)
	wt, err := f.store.provisionWorktree(f.ctx, f.run, f.task, 2)
	if err != nil || wt == nil || wt.StartCommit != tip || wt.StartChoice != "previous_tip" || f.git(wt.Path, "rev-parse", "HEAD") != tip {
		t.Fatalf("provisioned retry worktree=%+v want start %s: %v", wt, tip, err)
	}
	if f.task.Pending == nil {
		t.Fatal("fixture escalation disappeared")
	}
	f.task.Pending = nil
	start, _, err = f.store.worktreeStart(f.ctx, f.run, f.task)
	if err != nil || start != f.run.WorktreeBase.Commit {
		t.Fatalf("plain retry start=%s want base %s: %v", start, f.run.WorktreeBase.Commit, err)
	}
}

func TestReviewRetryWithoutCommittedWorkKeepsComputedStart(t *testing.T) {
	f := newOfferFixture(t)
	f.task.Attempts = []*attemptDoc{f.attempt}
	f.task.Pending = &pendingEscalation{Reasons: "add a case"}
	start, _, err := f.store.worktreeStart(f.ctx, f.run, f.task)
	if err != nil || start != f.run.WorktreeBase.Commit {
		t.Fatalf("review retry start=%s want computed base %s: %v", start, f.run.WorktreeBase.Commit, err)
	}
	if tip, err := f.store.reviewRetryPreviousTip(f.ctx, f.run, f.task); err != nil || tip != "" {
		t.Fatalf("uncommitted prior tip=%s want empty: %v", tip, err)
	}
	prepareRetryWorktreeProvisioning(t, f)
	wt, err := f.store.provisionWorktree(f.ctx, f.run, f.task, 2)
	if err != nil || wt == nil || wt.StartCommit != f.run.WorktreeBase.Commit || wt.StartChoice != "computed_start" {
		t.Fatalf("provisioned retry worktree=%+v want computed start %s: %v", wt, f.run.WorktreeBase.Commit, err)
	}
}

func TestReview398PinnedRoundTrip(t *testing.T) {
	f := newOfferFixture(t)
	f.write("retry.txt", "committed retry work\n")
	f.git(f.attempt.Worktree.Path, "add", "retry.txt")
	f.git(f.attempt.Worktree.Path, "commit", "--quiet", "-m", "retry work")
	tip := f.git(f.repo, "rev-parse", f.attempt.Worktree.Branch)
	f.task.Pending = &pendingEscalation{Reasons: "add a case"}
	secondBase := *f.run.WorktreeBase
	secondBase.Commit = tip
	second, err := gitworktree.Create(f.ctx, f.store.log, secondBase, filepath.Join(t.TempDir(), "retry2"), "gormlin/run1/retry2-a2")
	if err != nil {
		t.Fatal(err)
	}
	f.task.Attempts = []*attemptDoc{f.attempt, {ID: "attempt-2", Ordinal: 2, State: "completed", Worktree: &worktreeDoc{Path: second.Path, Branch: second.Branch, State: "active", StartCommit: tip}}}
	prepareRetryWorktreeProvisioning(t, f)
	third, err := f.store.provisionWorktree(f.ctx, f.run, f.task, 3)
	if err != nil || third == nil || third.StartCommit != tip || third.StartChoice != "previous_tip" || f.git(third.Path, "rev-parse", "HEAD") != tip {
		t.Fatalf("third retry worktree=%+v, want start %s from the committed attempt-1 tip: %v", third, tip, err)
	}
}

func prepareRetryWorktreeProvisioning(t *testing.T, f *offerFixture) {
	t.Helper()
	h, err := openDAGTestHomes(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	f.store.homes = h
	f.run.Isolation = "worktree"
	f.run.Workspace = &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: f.repo}}
}

func TestReviewRetryKeepsDependencyFoldWhenPriorTipDiverged(t *testing.T) {
	f := newOfferFixture(t)
	parentWT, err := gitworktree.Create(f.ctx, f.store.log, *f.run.WorktreeBase, filepath.Join(t.TempDir(), "parent"), "gormlin/run1/parent-a1")
	if err != nil {
		t.Fatal(err)
	}
	parent := &taskDoc{ID: "parent", Key: "parent", Current: "parent-attempt", State: "completed"}
	parentAttempt := &attemptDoc{ID: parent.Current, State: "completed", Worktree: &worktreeDoc{Path: parentWT.Path, Branch: parentWT.Branch, State: "active", StartCommit: f.run.WorktreeBase.Commit}}
	parent.Attempts = []*attemptDoc{parentAttempt}
	if err := os.WriteFile(filepath.Join(parentWT.Path, "parent.txt"), []byte("parent commit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(parentWT.Path, "add", "parent.txt")
	f.git(parentWT.Path, "commit", "--quiet", "-m", "parent work")
	if err := os.WriteFile(filepath.Join(f.attempt.Worktree.Path, "retry.txt"), []byte("prior attempt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(f.attempt.Worktree.Path, "add", "retry.txt")
	f.git(f.attempt.Worktree.Path, "commit", "--quiet", "-m", "prior attempt")
	previousTip := f.git(f.repo, "rev-parse", f.attempt.Worktree.Branch)
	f.task.Spec.DependsOn = []string{"parent"}
	f.task.Attempts = []*attemptDoc{f.attempt}
	f.task.Pending = &pendingEscalation{Reasons: "review reject"}
	f.run.Tasks = []*taskDoc{parent, f.task}
	f.run.Edges = []edgeDoc{{Parent: parent.ID, Child: f.task.ID}}
	start, parents, err := f.store.worktreeStart(f.ctx, f.run, f.task)
	if err != nil {
		t.Fatal(err)
	}
	if start == previousTip || len(parents) != 1 {
		t.Fatalf("start=%s prior=%s parents=%+v", start, previousTip, parents)
	}
	if _, err = exec.Command("git", "-C", f.repo, "cat-file", "-e", start).CombinedOutput(); err != nil {
		t.Fatalf("start commit %s is unavailable: %v", start, err)
	}
	merged, err := exec.Command("git", "-C", f.repo, "cat-file", "-e", start+":parent.txt").CombinedOutput()
	if err != nil {
		t.Fatalf("computed dependency fold lost parent content: %s", merged)
	}
}
