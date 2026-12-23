package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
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

// cleanupFailedAdd removes what a failed `git worktree add -b` left behind: the
// half-made worktree with its registration, then the branch. Both are this
// call's own (Create found neither before the add), and the branch goes only
// while it is still at the base commit and no other worktree has it checked
// out. It runs on a context of its own, so an add that ended at its deadline is
// cleaned up too. What could not be removed is logged and returned as a
// sentence for the caller's error.
func cleanupFailedAdd(ctx context.Context, log *slog.Logger, base Base, path, branch string, existedBefore bool) (left string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), addCleanupTimeout)
	defer cancel()
	if log == nil {
		log = slog.Default()
	}
	l := log.With("module", "gitworktree", "receipt", true, "repo", base.Repo, "branch", branch, "base_commit", base.Commit, "path", path)
	leave := func(reason string, detail any) string {
		l.Warn("worktree branch left after failed add", "reason", reason, "detail", fmt.Sprint(detail), "effect", "branch name unavailable until removed")
		return fmt.Sprintf(" The branch is still there (%s).", reason)
	}
	if existedBefore {
		return leave("branch_existed_before_add", "")
	}
	if err := removeHalfAdded(ctx, log, base.Repo, path); err != nil {
		l.Warn("half-made worktree left after failed add", "cause", err.Error(), "effect", "the folder or its registration stays until removed")
		return fmt.Sprintf(" The half-made worktree and its branch are still there: %v", err)
	}
	tip, found, err := branchTip(ctx, log, base.Repo, branch)
	switch {
	case err != nil:
		return leave("branch_unreadable", err)
	case !found:
		l.Info("worktree add failed before creating its branch")
		return ""
	case tip != base.Commit:
		return leave("branch_tip_not_base", tip)
	}
	checkedOut, err := branchCheckedOut(ctx, log, base.Repo, branch)
	if err != nil {
		return leave("worktree_list_unreadable", err)
	}
	if checkedOut {
		return leave("worktree_registered_for_branch", "")
	}
	if _, err = run(ctx, log, base.Repo, "update-ref", "-d", "refs/heads/"+branch, base.Commit); err != nil {
		return leave("branch_delete_failed", err)
	}
	l.Info("worktree branch removed after failed add")
	return ""
}

// removeHalfAdded removes the folder and the registration of an add that was
// cut off. Git keeps such a worktree locked while it makes it, so the removal
// is forced twice. Only if git cannot (the folder has no .git yet) is the folder
// deleted here and git told to drop its records of folders that are gone. A
// folder git has no registration for may be somebody else's and is left alone.
func removeHalfAdded(ctx context.Context, log *slog.Logger, repo, path string) error {
	_, registered, err := RegistrationAt(ctx, log, repo, path)
	if err != nil {
		return err
	}
	if !registered {
		log.Info("failed worktree add left no registration", "module", "gitworktree", "path", path, "effect", "a folder at this path is left alone")
		return nil
	}
	if err := guardCheckoutReparsePoints(ctx, log, path, "teardown"); err != nil {
		return err
	}
	_, gitErr := run(ctx, log, repo, "worktree", "remove", "--force", "--force", path)
	if _, err := os.Lstat(path); gitErr == nil && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := RemoveLeftover(ctx, log, path); err != nil {
		return err
	}
	if _, registered, err = RegistrationAt(ctx, log, repo, path); err != nil || !registered {
		return err
	}
	if _, err := run(ctx, log, repo, "worktree", "unlock", path); err != nil {
		log.Debug("half-made worktree was not locked", "module", "gitworktree", "path", path, "cause", err.Error())
	}
	if err := Prune(ctx, log, repo); err != nil {
		return err
	}
	if _, registered, err = RegistrationAt(ctx, log, repo, path); err == nil && registered {
		err = fmt.Errorf("git still lists worktree %q", path)
	}
	return err
}
