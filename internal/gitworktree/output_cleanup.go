package gitworktree

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// An untracked directory with a trailing slash is not an ordinary leaf: Git
// can represent a separate repository that way even with --untracked-files=all.
func reproducibleUntrackedOutput(path string) bool {
	return strings.HasPrefix(path, "out/") && !strings.HasSuffix(path, "/") && fs.ValidPath(path) &&
		ReproducibleIgnored(path)
}

// RemoveWorktreeBuildOutput removes only the untracked out/ leaves Git
// reported, after rechecking that it did not report any other change. It must
// be called for the proven linked checkout under the cleanup fence, immediately
// before the non-force worktree remove. Ignored output is already removed by
// Git; tracked paths, and everything outside out/, are not touched here.
func RemoveWorktreeBuildOutput(ctx context.Context, log *slog.Logger, path string) error {
	// No out path means there is nothing to retire; Git still performs its
	// own status check during the following non-force removal.
	if _, err := os.Lstat(filepath.Join(path, "out")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	count, paths, err := uncommittedPaths(ctx, log, path, true)
	if err != nil {
		return err
	}
	if count != 0 {
		return fail("worktree_has_changes", "Worktree %q gained %d non-build changes; build output was not removed.", path, count)
	}
	if len(paths) == 0 {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || worktreeReparsePoint(info) {
		return fail("worktree_output_root", "Worktree %q is not a real directory; build output was not removed.", path)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	if log == nil {
		log = slog.Default()
	}
	resolvedRoot, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	for _, name := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := removeOutputLeaf(ctx, log, root, resolvedRoot, name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail("worktree_output_remove", "Cannot remove build output %q in %q: %v", name, path, err)
		}
	}
	return nil
}

func removeOutputLeaf(ctx context.Context, log *slog.Logger, root *os.Root, resolvedRoot, path string) error {
	// Localize rejects cross-platform special names (e.g. Windows devices).
	local, err := filepath.Localize(path)
	if err != nil {
		return err
	}
	parts := strings.Split(local, string(filepath.Separator))
	for i := range parts {
		p := filepath.Join(parts[:i+1]...)
		info, err := root.Lstat(p)
		if err != nil {
			return err
		}
		if worktreeReparsePoint(info) {
			// Remove the link itself, never a child below it, and name any
			// external target at the same severity as the full checkout guard.
			return unlinkCheckoutReparsePoint(ctx, log, root, resolvedRoot, p, info, "build_output")
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return root.Remove(p)
		}
		if i == len(parts)-1 {
			// A concurrent replacement by a nonempty directory cannot expand
			// this operation: Remove, unlike RemoveAll, does not recurse.
			return root.Remove(p)
		}
	}
	return nil
}
