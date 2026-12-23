package gitworktree

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/hostgit"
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

// maxIgnoredCount bounds the walk of ignoredFileCount: a build output folder
// can hold very many files.
const maxIgnoredCount = 1000

// ignoredFileCount says for the log how many files git ignores in the
// checkout, beside the instruction files Create copied in: "3", "1000+", or
// "unknown: " and the cause. It never stops a removal.
func ignoredFileCount(ctx context.Context, log *slog.Logger, path string) string {
	entries, err := IgnoredPaths(ctx, log, path)
	count, visited := 0, 0
	for _, entry := range entries {
		if err != nil || slices.Contains(instructionFiles, entry) {
			continue
		}
		err = filepath.WalkDir(filepath.Join(path, filepath.FromSlash(entry)), func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if visited++; count == maxIgnoredCount || visited > 2*maxIgnoredCount {
				return errIgnoredBound
			}
			if !d.IsDir() {
				count++
			}
			return nil
		})
	}
	if errors.Is(err, errIgnoredBound) {
		return strconv.Itoa(count) + "+"
	}
	if err != nil {
		return "unknown: " + err.Error()
	}
	return strconv.Itoa(count)
}

var errIgnoredBound = errors.New("more ignored files than are counted")

// ReproducibleIgnored reports whether an ignored path from IgnoredPaths is
// known, regenerable output: the build output folder, and the instruction
// files Create copies into every worktree. Everything else that is ignored may
// be a worker's own uncommitted work.
func ReproducibleIgnored(p string) bool {
	return p == "out/" || p == "out" || strings.HasPrefix(p, "out/") || p == "CLAUDE.md" || p == "AGENTS.md"
}

// commonDir is the repository's shared git directory for the checkout at top,
// as an absolute path. Branch refs live there and outlive any linked checkout.
func commonDir(top string) (string, error) {
	repository, err := hostgit.Locate(top)
	return repository.CommonDir, err
}
