package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Remove removes the worktree checkout with git; the branch stays. It refuses
// a worktree with uncommitted changes (git's own rule), so work is never lost.
//
// Junctions inside the checkout are unlinked first, without touching their
// targets: Git for Windows treats a junction as a directory and deletes what
// it points at (observed 2026-12-01 with git 2.52.0.windows.1: a junction to a
// folder outside the checkout was emptied by `git worktree remove`; a
// directory symlink was not followed). Workers have junction-linked the main
// checkout's node_modules into worktrees.
//
// git deletes the files first and drops its registration even when a delete
// fails (a locked or busy file), leaving an unregistered half-tree. Its
// cleanliness check ran before anything was deleted, so the rest is ignored
// output or tracked files of a clean checkout: Remove finishes the delete
// itself (RemoveLeftover). If that fails too the error is typed
// worktree_remove_partial and names the real cause.
func Remove(ctx context.Context, log *slog.Logger, repo, path string) error {
	if log == nil {
		log = slog.Default()
	}
	// Only a folder git registered right now is ever deleted here, so the
	// finishing delete below can never reach a folder git did not own.
	if _, registered, err := RegistrationAt(ctx, log, repo, path); err != nil || !registered {
		return fail("worktree_remove", "Cannot remove worktree %q: it is not a registered linked worktree of %q (read error: %v)", path, repo, err)
	}
	if err := guardCheckoutReparsePoints(ctx, log, path, "teardown"); err != nil {
		return fail("worktree_junction_unlink", "Worktree %q was not removed: a junction inside it could not be unlinked first: %v", path, err)
	}
	// git's own check of the checkout runs a second git that reads the
	// configuration of any submodule, so the same check is made here and git is
	// told to skip its own. A locked worktree is still refused by git.
	if err := removable(ctx, log, path); err != nil {
		return fail("worktree_remove", "Cannot remove worktree %q: %v", path, err)
	}
	_, gitErr := run(ctx, log, repo, "worktree", "remove", "--force", path)
	if gitErr == nil {
		return nil
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return fail("worktree_remove", "Cannot remove worktree %q: %v", path, gitErr)
	}
	_, registered, regErr := RegistrationAt(ctx, log, repo, path)
	if regErr != nil || registered {
		// git refused before deleting anything (a lock), or its state cannot be read.
		return fail("worktree_remove", "Cannot remove worktree %q: %v", path, gitErr)
	}
	if err := RemoveLeftover(ctx, log, path); err != nil {
		return fail("worktree_remove_partial", "git dropped the registration of worktree %q but left files (%v); finishing the delete failed: %v", path, gitErr, err)
	}
	log.Info("worktree removal finished after git left files", "module", "gitworktree", "repo", repo, "path", path, "git_error", gitErr.Error(),
		"effect", "leftover files of a checkout git had found clean were deleted; junctions unlinked, never followed")
	return nil
}

// RemoveHalfDeleted removes a registered checkout a removal already started
// on: git status shows nothing but deleted tracked files (OnlyDeletions), so
// every byte is in git and --force loses nothing. Used only after an
// interrupted or failed removal of a checkout proven clean before it began.
func RemoveHalfDeleted(ctx context.Context, log *slog.Logger, repo, path string) error {
	if only, err := OnlyDeletions(ctx, log, path); err != nil || !only {
		return fail("worktree_remove", "Worktree %q is not a half-deleted clean checkout (status read error: %v); not forced.", path, err)
	}
	if _, registered, err := RegistrationAt(ctx, log, repo, path); err != nil || !registered {
		return fail("worktree_remove", "Cannot remove worktree %q: it is not a registered linked worktree of %q (read error: %v)", path, repo, err)
	}
	if err := guardCheckoutReparsePoints(ctx, log, path, "teardown"); err != nil {
		return fail("worktree_junction_unlink", "Worktree %q was not removed: a junction inside it could not be unlinked first: %v", path, err)
	}
	if _, err := run(ctx, log, repo, "worktree", "remove", "--force", path); err != nil {
		return fail("worktree_remove_partial", "Cannot finish removing half-deleted worktree %q: %v", path, err)
	}
	log.Info("half-deleted worktree removed with --force", "module", "gitworktree", "repo", repo, "path", path,
		"cause", "an earlier removal stopped part way; only deleted tracked files remained, all of them in git")
	return nil
}

// OnlyDeletions reports whether git status shows at least one change and every
// change is a tracked file deleted from the checkout (" D"): the state an
// interrupted removal leaves. Any modified, added, renamed or untracked path is false.
func OnlyDeletions(ctx context.Context, log *slog.Logger, path string) (bool, error) {
	out, err := runRaw(ctx, log, path, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return false, err
	}
	seen := 0
	for _, entry := range strings.Split(out, "\x00") {
		if entry == "" {
			continue
		}
		if !strings.HasPrefix(entry, " D ") {
			return false, nil
		}
		seen++
	}
	if inside, err := dirtySubmodules(ctx, log, path); err != nil || len(inside) > 0 {
		return false, err
	}
	return seen > 0, nil
}

// Prune drops git's records of linked worktrees whose folders are gone. git
// skips a locked record, which includes one `git worktree add` is creating.
func Prune(ctx context.Context, log *slog.Logger, repo string) error {
	if _, err := run(ctx, log, repo, "worktree", "prune"); err != nil {
		return fail("worktree_prune", "Cannot prune the worktree records of %q: %v", repo, err)
	}
	return nil
}

// RemoveLeftover deletes the files of a checkout git no longer registers:
// junctions are unlinked first and os.RemoveAll never follows a link (it
// removes the link itself) and clears read-only attributes on Windows. The
// caller proves path is a leftover of a checkout it removed.
func RemoveLeftover(ctx context.Context, log *slog.Logger, path string) error {
	if err := guardCheckoutReparsePoints(ctx, log, path, "teardown"); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

// guardCheckoutReparsePoints checks Windows links without walking their
// contents. It unlinks external reparse points (and internal junctions before
// deletion, because Git may traverse them) and leaves their targets alone. An
// unknown reparse point stops the operation rather than risking traversal.
func guardCheckoutReparsePoints(ctx context.Context, log *slog.Logger, root, phase string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) && phase == "teardown" {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || worktreeReparsePoint(info) {
		return fmt.Errorf("checkout root %q is not a real directory", root)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	opened, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer opened.Close()
	if log == nil {
		log = slog.Default()
	}
	type unlinkPlan struct {
		rel, path, target string
	}
	var links []unlinkPlan
	var external []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == root {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !worktreeReparsePoint(info) {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		target, err := opened.Readlink(rel)
		if err != nil {
			return fmt.Errorf("reading reparse target of %q: %w", p, err)
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(p), target)
		}
		// Resolve the Readlink destination, not the junction entry itself.
		// Windows EvalSymlinks can return the junction's own path unchanged.
		if resolved, err := filepath.EvalSymlinks(target); err == nil {
			target = resolved
		}
		if !PathWithin(resolvedRoot, target) {
			external = append(external, p+" -> "+target)
			links = append(links, unlinkPlan{rel, p, target})
		} else if phase != "setup" && info.Mode()&fs.ModeSymlink == 0 {
			links = append(links, unlinkPlan{rel, p, target})
		}
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(external) != 0 {
		log.WarnContext(ctx, "external worktree reparse points will be unlinked", "module", "gitworktree",
			"phase", phase, "path", root, "external_links", external, "effect", "only the links are removed; targets are not touched")
	}
	for _, link := range links {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Root.Remove acts on the entry itself and cannot leave the checkout
		// if an ancestor changes after the scan.
		if err := opened.Remove(link.rel); err != nil {
			return fmt.Errorf("unlinking reparse point %q to %q: %w", link.path, link.target, err)
		}
	}
	return nil
}

// MeasureCheckout is the bytes the files under path take, without following
// any link, and the first nested ".git" below the checkout's own (an
// independent repository or a submodule that removal would delete).
func MeasureCheckout(ctx context.Context, path string) (bytes int64, nestedGit string, err error) {
	own := filepath.Join(path, ".git")
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if d.Name() == ".git" && p != own && nestedGit == "" {
			nestedGit = p
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				bytes += info.Size()
			}
		}
		return nil
	})
	return bytes, nestedGit, err
}
