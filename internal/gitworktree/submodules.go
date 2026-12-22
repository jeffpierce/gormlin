package gitworktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/hostgit"
)

// submodules lists the paths the checkout's index records as another
// repository's commit, checked out or not.
func submodules(ctx context.Context, log *slog.Logger, path string) ([]string, error) {
	if noSubmodules(path) {
		return nil, nil
	}
	out, err := runRaw(ctx, log, path, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range strings.Split(out, "\x00") {
		if header, name, ok := strings.Cut(entry, "\t"); ok && strings.HasPrefix(header, "160000 ") {
			paths = append(paths, name)
		}
	}
	return paths, nil
}

// noSubmodules saves most checkouts a git process. Every index version writes
// an entry's mode as four bytes, so an index without the bytes of mode 160000
// has no submodule. An index that keeps entries in a second file ("link") or
// cannot be read is left to git.
func noSubmodules(path string) bool {
	repository, err := hostgit.Locate(path)
	if err != nil {
		return false
	}
	index, err := os.ReadFile(filepath.Join(repository.GitDir, "index"))
	return err == nil && !bytes.Contains(index, []byte{0, 0, 0xE0, 0}) && !bytes.Contains(index, []byte("link"))
}

// dirtySubmodules lists the checked-out submodules that hold uncommitted or
// untracked work. git status and git diff would run a second git inside each,
// with that submodule's own configuration, so they are told not to look and
// each is asked here like any other repository.
func dirtySubmodules(ctx context.Context, log *slog.Logger, path string) ([]string, error) {
	names, err := submodules(ctx, log, path)
	if err != nil {
		return nil, err
	}
	var dirty []string
	for _, name := range names {
		inside := filepath.Join(path, filepath.FromSlash(name))
		if _, err := os.Lstat(filepath.Join(inside, ".git")); errors.Is(err, os.ErrNotExist) {
			continue // not checked out
		} else if err != nil {
			return nil, err
		}
		status, err := runRaw(ctx, log, inside, "status", "--porcelain=v1", "-z", "--untracked-files=all")
		if err != nil {
			return nil, err
		}
		if status == "" {
			nested, err := dirtySubmodules(ctx, log, inside)
			if err != nil {
				return nil, err
			}
			if len(nested) == 0 {
				continue
			}
		}
		dirty = append(dirty, name)
	}
	return dirty, nil
}

// removable is git's own rule for `git worktree remove`: no submodules, and
// nothing modified or untracked.
func removable(ctx context.Context, log *slog.Logger, path string) error {
	names, err := submodules(ctx, log, path)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		return errors.New("working trees containing submodules cannot be removed")
	}
	status, err := runRaw(ctx, log, path, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("%q contains modified or untracked files", path)
	}
	return nil
}
