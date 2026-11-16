package runartifacts

import (
	"context"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/depwait"
)

// pathspecBytes bounds the paths one Git status invocation is given, well
// under the Windows command-line limit of 32,767 characters.
const pathspecBytes = 24 << 10

// gitStatusChanges asks Git, once per batch of paths in one repository, which
// of the named paths differ from HEAD or the index or are untracked: what
// `git status` reports for each. Paths are literal (no wildcard matching) and
// relative to the repository root, as Git's porcelain output reports them. A
// named directory counts as changed when anything under it is reported. Git
// takes no optional locks, so a person's own Git command never meets one.
func gitStatusChanges(ctx context.Context, root string, paths []string) (map[string]bool, int, error) {
	changed := make(map[string]bool, len(paths))
	runs := 0
	for _, batch := range pathspecBatches(paths) {
		args := append([]string{"--no-optional-locks", "--literal-pathspecs", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--"}, batch...)
		started := time.Now()
		output, err := git(ctx, root, args...)
		depwait.Record(ctx, "run artifacts: git status", time.Since(started))
		runs++
		if err != nil {
			return nil, runs, err
		}
		reported := porcelainPaths(output)
		for _, path := range batch {
			if reportedUnder(reported, pathKey(path)) {
				changed[pathKey(path)] = true
			}
		}
	}
	return changed, runs, nil
}

func pathspecBatches(paths []string) [][]string {
	var batches [][]string
	var current []string
	size := 0
	for _, path := range paths {
		if len(current) > 0 && size+len(path)+3 > pathspecBytes {
			batches = append(batches, current)
			current, size = nil, 0
		}
		current = append(current, path)
		size += len(path) + 3
	}
	if len(current) > 0 {
		batches = append(batches, current)
	}
	return batches
}

// porcelainPaths reads `git status --porcelain=v1 -z`: "XY path" entries, and
// for a rename or copy recorded in the index the original path as the entry
// that follows. Both paths of a rename count as reported.
func porcelainPaths(output []byte) map[string]bool {
	reported := map[string]bool{}
	entries := strings.Split(string(output), "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		reported[pathKey(entry[3:])] = true
		if (entry[0] == 'R' || entry[0] == 'C') && i+1 < len(entries) {
			i++
			reported[pathKey(entries[i])] = true
		}
	}
	return reported
}

func reportedUnder(reported map[string]bool, path string) bool {
	if reported[path] {
		return true
	}
	prefix := strings.TrimSuffix(path, "/") + "/"
	for name := range reported {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// pathKey compares repository paths the way Git does on the platform: Windows
// file systems ignore case, so Git there does too.
func pathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}
