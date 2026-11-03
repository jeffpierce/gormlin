package gitworktree

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// Worktree is one worker attempt's checkout.
type Worktree struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
}

// Create adds a worktree at path on a new branch started at base.Commit. The
// branch and path must not exist: a name collision means two attempts were
// given one name, which is reported, never reused. A failed add fails here
// with git's error and the path length (Windows long-path failures name
// themselves), after removing only a branch this call itself created.
func Create(ctx context.Context, log *slog.Logger, base Base, path, branch string) (Worktree, error) {
	if !filepath.IsAbs(path) {
		return Worktree{}, fail("worktree_path", "Worktree path %q is not absolute.", path)
	}
	if _, err := os.Stat(path); err == nil {
		return Worktree{}, fail("worktree_exists", "Worktree path %q already exists.", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Worktree{}, fail("worktree_parent", "Cannot create the worktree parent directory: %v", err)
	}
	_, existed, err := branchTip(ctx, log, base.Repo, branch)
	if err != nil {
		return Worktree{}, fail("worktree_branch_unreadable", "Cannot read branch %q before creating its worktree: %v", branch, err)
	}
	if _, err = run(ctx, log, base.Repo, "worktree", "add", "-b", branch, path, base.Commit); err != nil {
		if log != nil {
			log.Warn("git worktree add failed", "module", "gitworktree", "repo", base.Repo, "branch", branch, "path", path,
				"path_length", PathLength(path), "base_commit", base.Commit, "cause", err.Error())
		}
		cleanupFailedAdd(ctx, log, base, path, branch, existed)
		return Worktree{}, fail("worktree_add", "Cannot create worktree %q (path length %d) on branch %q: %v", path, PathLength(path), branch, err)
	}
	return Worktree{Path: path, Branch: branch}, nil
}

// Remove removes the worktree checkout with git; the branch stays. It refuses
// a worktree with uncommitted changes (git's own rule), so work is never lost.
func Remove(ctx context.Context, log *slog.Logger, repo, path string) error {
	if _, err := run(ctx, log, repo, "worktree", "remove", path); err != nil {
		return fail("worktree_remove", "Cannot remove worktree %q: %v", path, err)
	}
	return nil
}

// ChangedPaths lists every path in the worktree that differs from its HEAD,
// including untracked files. The worktree belongs to one worker, so every
// difference is that worker's.
func ChangedPaths(ctx context.Context, log *slog.Logger, path string) ([]string, error) {
	out, err := runRaw(ctx, log, path, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, fail("worktree_status", "Cannot read the worktree status of %q: %v", path, err)
	}
	var paths []string
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 {
			continue
		}
		paths = append(paths, entry[3:])
		if entry[0] == 'R' || entry[0] == 'C' {
			i++ // the rename source follows as its own field
		}
	}
	return paths, nil
}

// Discard removes a worktree that no worker ever used, and its branch.
func Discard(ctx context.Context, log *slog.Logger, repo, path, branch string) error {
	if err := Remove(ctx, log, repo, path); err != nil {
		return err
	}
	if _, err := run(ctx, log, repo, "branch", "-D", branch); err != nil {
		return fail("branch_delete", "Cannot delete unused branch %q: %v", branch, err)
	}
	return nil
}
