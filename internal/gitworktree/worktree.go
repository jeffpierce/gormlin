package gitworktree

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/hostgit"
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
// themselves). Nothing is removed then: another Git process may have made what
// is at that path or branch, so the next start takes another name. Once added,
// the source checkout's ignored CLAUDE.md and AGENTS.md are copied in
// (copyInstructions); a failed copy is logged and never fails the add.
func Create(ctx context.Context, log *slog.Logger, base Base, path, branch string) (Worktree, error) {
	if !filepath.IsAbs(path) {
		return Worktree{}, fail("worktree_path", "Worktree path %q is not absolute.", path)
	}
	if _, err := os.Lstat(path); err == nil {
		return Worktree{}, fail("worktree_exists", "Worktree path %q already exists.", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Worktree{}, fail("worktree_path", "Cannot check new worktree path %q: %v", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Worktree{}, fail("worktree_parent", "Cannot create the worktree parent directory: %v", err)
	}
	if _, err := runRequest(ctx, log, hostgit.Request{Dir: base.Repo, NewWorktree: path, Args: []string{"worktree", "add", "-b", branch, path, base.Commit}}); err != nil {
		if log != nil {
			log.Warn("git worktree add failed", "module", "gitworktree", "repo", base.Repo, "branch", branch, "path", path,
				"path_length", PathLength(path), "base_commit", base.Commit, "cause", err.Error(), "effect", "what the add left stays; the next start uses another name")
		}
		return Worktree{}, fail("worktree_add", "Cannot create worktree %q (path length %d) on branch %q: %v", path, PathLength(path), branch, err)
	}
	if err := guardCheckoutReparsePoints(ctx, log, path, "setup"); err != nil {
		return Worktree{}, fail("worktree_reparse_setup", "Worktree %q was left registered and not handed to the worker: its reparse-point scan failed: %v", path, err)
	}
	copyInstructions(ctx, log, base.Repo, path)
	return Worktree{Path: path, Branch: branch}, nil
}

// ChangedPaths lists every path whose current file in the worktree differs
// from the run base commit, whether the worker committed the change or not,
// plus every untracked file. A rename is its deleted source and its added
// destination; a deletion is the deleted path. It also returns the worktree's
// HEAD commit it compared. The worktree belongs to one worker, so every
// difference is that worker's.
func ChangedPaths(ctx context.Context, log *slog.Logger, path, base string) (paths []string, head string, err error) {
	if base == "" {
		return nil, "", fail("worktree_base_missing", "No base commit was given to compare worktree %q against.", path)
	}
	head, err = run(ctx, log, path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return nil, "", fail("worktree_head", "Cannot read the HEAD commit of worktree %q: %v", path, err)
	}
	tracked, err := runRaw(ctx, log, path, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", base, "--")
	if err != nil {
		return nil, head, fail("worktree_diff", "Cannot compare worktree %q with base commit %s: %v", path, base, err)
	}
	untracked, err := runRaw(ctx, log, path, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, head, fail("worktree_untracked", "Cannot list the untracked files of worktree %q: %v", path, err)
	}
	inside, err := dirtySubmodules(ctx, log, path)
	if err != nil {
		return nil, head, fail("worktree_submodules", "Cannot read the submodules of worktree %q: %v", path, err)
	}
	seen := map[string]bool{}
	for _, entry := range append(strings.Split(tracked+"\x00"+untracked, "\x00"), inside...) {
		if entry != "" && !seen[entry] {
			seen[entry] = true
			paths = append(paths, entry)
		}
	}
	return paths, head, nil
}

// UncommittedPathCount reports paths Git considers modified, added, deleted or
// untracked in the checkout. It reads porcelain output so callers can refuse
// destructive cleanup without interpreting localized status text.
func UncommittedPathCount(ctx context.Context, log *slog.Logger, path string) (int, error) {
	count, _, err := uncommittedPaths(ctx, log, path, false)
	return count, err
}

// WorktreeCleanupPathCount is zero if the only changes are positively
// identified untracked build output. Otherwise count all uncommitted paths
// for the retained-checkout receipt, including the output that also stays.
func WorktreeCleanupPathCount(ctx context.Context, log *slog.Logger, path string) (int, error) {
	count, output, err := uncommittedPaths(ctx, log, path, true)
	if count != 0 {
		count += len(output)
	}
	return count, err
}

func uncommittedPaths(ctx context.Context, log *slog.Logger, path string, allowOutput bool) (count int, output []string, err error) {
	out, err := runRaw(ctx, log, path, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return 0, nil, fail("worktree_status", "Cannot read uncommitted paths in worktree %q: %v", path, err)
	}
	inside, err := dirtySubmodules(ctx, log, path)
	if err != nil {
		return 0, nil, fail("worktree_submodules", "Cannot read the submodules of worktree %q: %v", path, err)
	}
	entries := strings.Split(out, "\x00")
	for _, submodule := range inside {
		if !slices.ContainsFunc(entries, func(entry string) bool { return len(entry) > 3 && entry[3:] == submodule }) {
			count++
		}
	}
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if entry == "" {
			continue
		}
		if allowOutput && strings.HasPrefix(entry, "?? ") && reproducibleUntrackedOutput(entry[3:]) {
			output = append(output, entry[3:])
			continue
		}
		count++
		if len(entry) >= 2 && (entry[0] == 'R' || entry[1] == 'R' || entry[0] == 'C' || entry[1] == 'C') {
			i++ // porcelain -z emits the original path as a separate entry
		}
	}
	return count, output, nil
}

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

// BranchTip is the commit branch names in repo, or "" when there is no such branch.
func BranchTip(ctx context.Context, log *slog.Logger, repo, branch string) (string, error) {
	tip, _, err := branchTip(ctx, log, repo, branch)
	return tip, err
}

// Discard removes a worktree that holds no work, and its branch. Work is a
// branch tip or worktree HEAD other than base, any uncommitted or untracked
// change, or an ignored file that is not build output. A worktree holding work is refused with a typed cause naming the
// branch, its tip and the base, and both the worktree and branch are kept.
// The branch delete is a compare-and-delete on base.
func Discard(ctx context.Context, log *slog.Logger, repo, path, branch, base string) error {
	if log == nil {
		log = slog.Default()
	}
	l := log.With("module", "gitworktree", "repo", repo, "path", path, "branch", branch, "base_commit", base)
	refuse := func(err error, tip string) error {
		l.Warn("worktree discard failed", "branch_tip", tip, "cause", err.Error(), "effect", "worktree and branch kept")
		return err
	}
	// refuseKept is the by-design refusal: the worktree holds work or has moved,
	// so Discard keeps both it and the branch, which is the product doing its job.
	refuseKept := func(err error, tip string) error {
		l.Info("worktree discard refused", "receipt", true, "branch_tip", tip, "cause", err.Error(), "effect", "worktree and branch kept")
		return err
	}
	tip, found, err := branchTip(ctx, log, repo, branch)
	switch {
	case err != nil:
		return refuse(fail("branch_unreadable", "Cannot read branch %q before discarding worktree %q: %v", branch, path, err), "")
	case !found:
		return refuseKept(fail("branch_missing", "Branch %q does not exist (base %s); worktree %q is kept.", branch, base, path), "")
	case tip != base:
		return refuseKept(fail("branch_has_work", "Branch %q holds work: its tip %s is not the base commit %s. The worktree %q and the branch are kept.",
			branch, tip, base, path), tip)
	}
	paths, head, err := ChangedPaths(ctx, log, path, base)
	switch {
	case err != nil:
		return refuse(err, tip)
	case head != base:
		return refuseKept(fail("worktree_head_moved", "Worktree %q is at %s, not at the base commit %s of branch %q (tip %s). The worktree and the branch are kept.",
			path, head, base, branch, tip), tip)
	case len(paths) > 0:
		return refuseKept(fail("worktree_has_changes", "Worktree %q on branch %q (tip %s, base %s) has %d uncommitted or untracked changes, first %q. The worktree and the branch are kept.",
			path, branch, tip, base, len(paths), paths[0]), tip)
	}
	ignored, err := IgnoredPaths(ctx, log, path)
	if err != nil {
		return refuse(err, tip)
	}
	if ignored = slices.DeleteFunc(ignored, ReproducibleIgnored); len(ignored) > 0 {
		return refuseKept(fail(CauseIgnoredFiles, "Worktree %q on branch %q holds files git ignores, first %q. The worktree and the branch are kept.", path, branch, ignored[0]), tip)
	}
	if err = Remove(ctx, log, repo, path); err != nil {
		return refuse(err, tip)
	}
	if _, err = run(ctx, log, repo, "update-ref", "-d", "refs/heads/"+branch, base); err != nil {
		err = fail("branch_delete", "Worktree %q was removed, but its unused branch %q at base %s could not be deleted: %v", path, branch, base, err)
		l.Warn("worktree removed; branch delete failed", "branch_tip", tip, "cause", err.Error(), "effect", "unused branch left in the repository")
		return err
	}
	l.Info("worktree discarded with its unused branch", "receipt", true, "branch_tip", tip)
	return nil
}
