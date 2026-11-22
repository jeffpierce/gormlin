package dag

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

// branchMovedMarker is the review layer's refusal text when the worktree's HEAD
// is no longer the attempt branch (internal/review/worktree_integrity.go).
const branchMovedMarker = "task worktree branch changed"

// nameMovedBranch turns the review layer's bare "task worktree branch changed"
// into one that names the attempt branch and its tip against what the worktree
// has checked out now, so the operator can see where the worker took it.
func (s *Store) nameMovedBranch(ctx context.Context, run *runDoc, a *attemptDoc, cause error) error {
	if cause == nil || !strings.Contains(cause.Error(), branchMovedMarker) || run.WorktreeBase == nil {
		return cause
	}
	log := s.admissionLogger(ctx)
	want := a.Worktree.Branch
	wantTip, err := gitworktree.BranchTip(ctx, log, run.WorktreeBase.Repo, want)
	if err != nil {
		wantTip = "unreadable: " + err.Error()
	} else if wantTip == "" {
		wantTip = "branch no longer exists"
	}
	now := worktreeHead(a.Worktree.Path)
	if branch, ok := strings.CutPrefix(now, "refs/heads/"); ok {
		tip, terr := gitworktree.BranchTip(ctx, log, run.WorktreeBase.Repo, branch)
		if terr != nil {
			tip = "unreadable: " + terr.Error()
		}
		now = fmt.Sprintf("%s @ %s", now, tip)
	}
	named := fmt.Errorf("%w: attempt branch refs/heads/%s @ %s, but the worktree has %s checked out (the worker moved its own branch)", cause, want, wantTip, now)
	log.Warn("DAG worktree offer refused: worker moved the attempt branch", "module", "dag", "run_id", run.RunID, "attempt_id", a.ID,
		"expected_branch", "refs/heads/"+want, "expected_tip", wantTip, "worktree_head", now)
	return named
}

// worktreeHead reads a linked worktree's HEAD file: "refs/heads/x" when on a
// branch, the commit id when detached, or "unreadable: ..." when it cannot be
// read. No git process is run, so it works when git itself is what timed out.
func worktreeHead(path string) string {
	gitdir := filepath.Join(path, ".git")
	if b, err := os.ReadFile(gitdir); err == nil {
		dir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
		if !ok {
			return "unreadable: .git file has no gitdir line"
		}
		gitdir = strings.TrimSpace(dir)
		if !filepath.IsAbs(gitdir) {
			gitdir = filepath.Join(path, gitdir)
		}
	}
	b, err := os.ReadFile(filepath.Join(gitdir, "HEAD"))
	if err != nil {
		return "unreadable: " + err.Error()
	}
	head := strings.TrimSpace(string(b))
	if ref, ok := strings.CutPrefix(head, "ref:"); ok {
		return strings.TrimSpace(ref)
	}
	return "detached " + head
}
