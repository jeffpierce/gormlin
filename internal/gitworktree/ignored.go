package gitworktree

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
)

// IgnoredPaths lists what the checkout's ignore rules hide, one entry per
// ignored file or fully ignored directory (directories end in "/"). git status
// does not show these, and removing a checkout deletes them, so a caller that
// must not destroy work reads this list as well.
func IgnoredPaths(ctx context.Context, log *slog.Logger, path string) ([]string, error) {
	out, err := runRaw(ctx, log, path, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return nil, fail("worktree_ignored", "Cannot list the ignored paths of worktree %q: %v", path, err)
	}
	var paths []string
	for _, entry := range strings.Split(out, "\x00") {
		if entry != "" {
			paths = append(paths, entry)
		}
	}
	return paths, nil
}

// ReproducibleIgnored reports whether an ignored path from IgnoredPaths is
// known, regenerable output: the build output folder, and the instruction
// files Create copies into every worktree. Everything else that is ignored may
// be a worker's own uncommitted work.
func ReproducibleIgnored(p string) bool {
	return p == "out/" || p == "out" || strings.HasPrefix(p, "out/") || p == "CLAUDE.md" || p == "AGENTS.md"
}

// commonDir is the repository's shared git directory for the checkout at top,
// as an absolute path. Branch refs live there and outlive any linked checkout.
func commonDir(ctx context.Context, log *slog.Logger, top string) (string, error) {
	dir, err := run(ctx, log, top, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	dir = filepath.FromSlash(dir)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(top, dir)
	}
	return filepath.Clean(dir), nil
}
