package gitworktree

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// branchTip is the commit refs/heads/<branch> names; found is false when no
// such branch exists. The ref name is matched exactly, never as a prefix.
func branchTip(ctx context.Context, log *slog.Logger, repo, branch string) (tip string, found bool, err error) {
	ref := "refs/heads/" + branch
	out, err := run(ctx, log, repo, "for-each-ref", "--format=%(refname) %(objectname)", ref)
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if name, sha, ok := strings.Cut(line, " "); ok && name == ref {
			return sha, true, nil
		}
	}
	return "", false, nil
}

// branchCheckedOut reports whether any registered worktree has branch checked out.
func branchCheckedOut(ctx context.Context, log *slog.Logger, repo, branch string) (bool, error) {
	out, err := run(ctx, log, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "branch refs/heads/"+branch {
			return true, nil
		}
	}
	return false, nil
}

// cleanupFailedAdd deletes the branch a failed `git worktree add -b` left
// behind, so the attempt's name can be used again. It deletes only a branch
// this same call created (absent before the add), still at the base commit
// the add was given, with no worktree registered for it. The delete is a
// compare-and-delete on that commit. Otherwise the branch is left, and the
// log says why. No other branch is ever touched.
func cleanupFailedAdd(ctx context.Context, log *slog.Logger, base Base, path, branch string, existedBefore bool) {
	if log == nil {
		log = slog.Default()
	}
	l := log.With("module", "gitworktree", "receipt", true, "repo", base.Repo, "branch", branch, "base_commit", base.Commit, "path", path)
	leave := func(reason string, detail any) {
		l.Warn("worktree branch left after failed add", "reason", reason, "detail", fmt.Sprint(detail), "effect", "branch name unavailable until removed")
	}
	if existedBefore {
		leave("branch_existed_before_add", "")
		return
	}
	tip, found, err := branchTip(ctx, log, base.Repo, branch)
	switch {
	case err != nil:
		leave("branch_unreadable", err)
		return
	case !found:
		l.Info("worktree add failed before creating its branch")
		return
	case tip != base.Commit:
		leave("branch_tip_not_base", tip)
		return
	}
	checkedOut, err := branchCheckedOut(ctx, log, base.Repo, branch)
	if err != nil {
		leave("worktree_list_unreadable", err)
		return
	}
	if checkedOut {
		leave("worktree_registered_for_branch", "")
		return
	}
	if _, err = run(ctx, log, base.Repo, "update-ref", "-d", "refs/heads/"+branch, base.Commit); err != nil {
		leave("branch_delete_failed", err)
		return
	}
	l.Info("worktree branch removed after failed add")
}
