package dag

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// branchMovedMarker is the review layer's refusal text when the worktree's HEAD
// is no longer the attempt branch (internal/review/worktree_integrity.go).
const branchMovedMarker = "task worktree branch changed"

// causeWorktreeMetadata is the typed cause for worktree metadata (a .git
// file or HEAD) that could not be read or did not hold a ref or commit ID.
const causeWorktreeMetadata = "worktree_metadata_malformed"

// refuseOffHostBranch refuses a call that finishes a task while its worktree is
// not known to be on the host's branch, the only one its work is taken from.
func (s *Store) refuseOffHostBranch(ctx context.Context, origin seam.OpaqueID) error {
	run, err := s.runOfOrigin(origin)
	if err != nil || run == nil {
		return err
	}
	_, a := run.attemptByOrigin(origin)
	if a.Worktree == nil {
		return nil
	}
	head := worktreeHead(a.Worktree.Path)
	if head.problem != "" {
		// With reftable refs the HEAD file is a stub; git knows the branch.
		if now, found, err := gitworktree.Inspect(ctx, s.log, a.Worktree.Path); err == nil && found {
			head = headRead{ref: now.Ref}
		}
	}
	at := "branch " + strings.TrimPrefix(head.ref, "refs/heads/")
	switch {
	case head.ref == "refs/heads/"+a.Worktree.Branch:
		return nil
	case head.commit != "":
		at = "no branch (detached HEAD at " + head.commit + ")"
	case head.problem != "":
		at = "an unknown branch (" + head.problem + ")"
	}
	return invalid("worktree_off_host_branch", fmt.Sprintf("The task is not finished. The worktree is on %s. Only the host's branch %s counts. "+
		"Bring the commits that belong to this task onto it without losing uncommitted or ignored files, be on it, and make the same call again. If git refuses, ask with dag task_hold.", at, a.Worktree.Branch))
}

// nameMovedBranch turns the review layer's bare "task worktree branch changed"
// into one that names the attempt branch and its tip against what the worktree
// has checked out now, so the operator can see where the worker took it. Only
// validated refs and commit IDs are named, never file contents, paths or git's
// error text: the result goes into the run file, a log line and the event's
// cause. Unreadable or malformed metadata adds a typed cause naming the problem.
func (s *Store) nameMovedBranch(ctx context.Context, run *runDoc, a *attemptDoc, cause error) error {
	if cause == nil || !strings.Contains(cause.Error(), branchMovedMarker) || run.WorktreeBase == nil {
		return cause
	}
	log := s.admissionLogger(ctx)
	want := safeRefText("refs/heads/" + a.Worktree.Branch)
	wantTip := tipText(gitworktree.BranchTip(ctx, log, run.WorktreeBase.Repo, a.Worktree.Branch))
	head := worktreeHead(a.Worktree.Path)
	now := head.String()
	if branch, ok := strings.CutPrefix(head.ref, "refs/heads/"); ok {
		now = fmt.Sprintf("%s @ %s", now, tipText(gitworktree.BranchTip(ctx, log, run.WorktreeBase.Repo, branch)))
	}
	named := fmt.Errorf("%w: attempt branch %s @ %s, but the worktree has %s checked out (the worker moved its own branch)", cause, want, wantTip, now)
	log.Warn("DAG worktree offer refused: worker moved the attempt branch", "module", "dag", "run_id", run.RunID, "attempt_id", a.ID,
		"expected_branch", want, "expected_tip", wantTip, "worktree_head", now)
	if head.problem != "" {
		return errors.Join(invalid(causeWorktreeMetadata, "The worktree's "+head.problem+"."), named)
	}
	return named
}

// headRead is a linked worktree's HEAD: a validated branch ref, a validated
// detached commit ID, or a closed problem name.
type headRead struct{ ref, commit, problem string }

func (h headRead) String() string {
	switch {
	case h.ref != "":
		return h.ref
	case h.commit != "":
		return "detached " + h.commit
	}
	return h.problem
}

// worktreeHead reads a linked worktree's HEAD file. No git process is run, so
// it works when git itself is what timed out. Nothing read is passed on
// unless it is a valid branch ref or commit ID.
func worktreeHead(path string) headRead {
	gitdir := filepath.Join(path, ".git")
	if b, err := os.ReadFile(gitdir); err == nil {
		dir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
		if !ok {
			return headRead{problem: ".git file has no gitdir line"}
		}
		gitdir = strings.TrimSpace(dir)
		if !filepath.IsAbs(gitdir) {
			gitdir = filepath.Join(path, gitdir)
		}
	}
	b, err := os.ReadFile(filepath.Join(gitdir, "HEAD"))
	if err != nil {
		return headRead{problem: "HEAD is unreadable"}
	}
	head := strings.TrimSpace(string(b))
	if ref, ok := strings.CutPrefix(head, "ref:"); ok {
		if r, valid := safeRef(strings.TrimSpace(ref)); valid {
			return headRead{ref: r}
		}
		return headRead{problem: "HEAD names a malformed ref"}
	}
	if c, valid := safeCommit(head); valid {
		return headRead{commit: c}
	}
	return headRead{problem: "HEAD holds no ref or commit ID"}
}
