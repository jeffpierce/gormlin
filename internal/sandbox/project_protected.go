package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The operating systems keep a protected place closed by its path. That holds
// only while the place stays at its path, so every folder between a folder a
// command may write and a protected place must not be renamed or replaced.

// FoldersAbove are the existing folders strictly between root and path, the
// outermost first. Empty when path is not below root. A file that stands where
// a folder would have to be counts as one.
func FoldersAbove(root, path string) []string {
	var out []string
	if !within(root, path) {
		return nil
	}
	for dir := filepath.Dir(path); dir != root && within(root, dir); dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); err == nil {
			out = append(out, dir)
		}
	}
	slices.Reverse(out)
	return out
}

// FirstMissing is path, or the first folder on the way to it that does not
// exist. Nothing can be put on the way to path while that one is closed.
func FirstMissing(path string) string {
	for {
		parent := filepath.Dir(path)
		if _, err := os.Lstat(parent); parent == path || !errors.Is(err, os.ErrNotExist) {
			return path
		}
		path = parent
	}
}

// foldersToKeep are the folders of the project above everything a command may
// not reach or change there.
func (l launchSpec) foldersToKeep() []string {
	var out []string
	for _, deny := range l.project.denied {
		out = append(out, FoldersAbove(l.workspace, deny.Path)...)
	}
	for _, path := range l.project.noWrite {
		out = append(out, FoldersAbove(l.workspace, path)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ownFoldersBelow reports that an operator's rule closes a folder that holds
// Gormlin's own cache or temporary folder. Those stay open to a command: they
// hold nothing of the operator's.
func (l launchSpec) ownFoldersBelow(deny seam.ProjectDeniedPath) bool {
	return deny.Class == seam.ProjectDeniedByRule && !within(deny.Path, l.workspace) &&
		(within(deny.Path, l.temp) || within(deny.Path, l.cache))
}

// closeAroundOwnFolders handles such rules. Windows applies the grant below a
// closed folder. Elsewhere the closed folder is left out of what is granted,
// which is possible only when no granted folder holds it.
func (p *projectLaunch) closeAroundOwnFolders(l launchSpec) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	var kept []seam.ProjectDeniedPath
	for _, deny := range p.denied {
		if !l.ownFoldersBelow(deny) {
			kept = append(kept, deny)
			continue
		}
		if belowAny(append([]string{l.workspace}, p.added...), deny.Path) {
			return errors.New("a rule denies a folder that holds Gormlin's own temporary folder or build cache, inside a folder commands may read")
		}
		p.readOnly = slices.DeleteFunc(p.readOnly, func(mount projectMount) bool { return within(deny.Path, mount.real) })
	}
	p.denied = kept
	return nil
}
