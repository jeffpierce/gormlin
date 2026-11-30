package gitworktree

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// HiddenTrackedPaths lists tracked files whose index entry carries git's
// assume-unchanged or skip-worktree bit. git status and git diff do not look at
// such a file, so an edited one shows a clean checkout while removing the
// checkout would delete the edit. Each entry is "<bit>: <path>" where bit is
// "assume-unchanged" or "skip-worktree".
func HiddenTrackedPaths(ctx context.Context, log *slog.Logger, path string) ([]string, error) {
	out, err := runRaw(ctx, log, path, "ls-files", "-v", "-z")
	if err != nil {
		return nil, fail("worktree_hidden_tracked", "Cannot list the index flags of worktree %q: %v", path, err)
	}
	var hidden []string
	for _, entry := range strings.Split(out, "\x00") {
		if len(entry) < 3 {
			continue
		}
		// -v prefixes "<tag> ": S is skip-worktree, a lower-case tag is assume-unchanged
		// (s is both).
		tag, name := entry[0], entry[2:]
		switch {
		case tag == 'S' || tag == 's':
			hidden = append(hidden, "skip-worktree: "+name)
		case tag >= 'a' && tag <= 'z':
			hidden = append(hidden, "assume-unchanged: "+name)
		}
	}
	return hidden, nil
}

// maxNestedScan bounds how many folder entries one scan for a nested
// repository visits; a bigger tree is reported as an error, which keeps it.
const maxNestedScan = 1_000_000

// NestedRepository looks inside the folder rel (a path from IgnoredPaths) of the
// checkout at top for a .git entry, which marks an independent repository or a
// git directory that removing the checkout would delete with it. It returns the
// path of the first one found, or "" when there is none. A tree too big to scan,
// or one that cannot be read, is an error: the caller keeps the checkout.
func NestedRepository(ctx context.Context, top, rel string) (string, error) {
	root := filepath.Join(top, filepath.FromSlash(rel))
	visited := 0
	found := ""
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if visited++; visited > maxNestedScan {
			return fail("worktree_nested_scan_limit", "More than %d entries under %q; not scanned for nested repositories.", maxNestedScan, root)
		}
		if visited%1024 == 0 {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
		}
		if d.Name() == ".git" && p != root {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return found, nil
}

// PathWithinResolved is PathWithin that also compares the paths after symbolic
// links, junctions and short names are resolved, so a git directory reported
// under one spelling is still seen inside a checkout known by another.
func PathWithinResolved(root, path string) bool {
	if PathWithin(root, path) {
		return true
	}
	r, rerr := filepath.EvalSymlinks(root)
	p, perr := filepath.EvalSymlinks(path)
	return rerr == nil && perr == nil && PathWithin(r, p)
}
