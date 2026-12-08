// Package pathid gives one path identity to every decision that compares
// paths: the Project read boundary and the operator's path permission rules.
// A path is resolved the same way for both (links, Windows junctions and ".."
// followed), and containment is decided by file identity, not by spelling, so
// a case-insensitive volume, a case-sensitive folder or a link cannot make the
// two decisions disagree.
package pathid

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Resolve returns the real path of path: every link, junction and ".."
// resolved. A path that does not exist yet resolves through its nearest
// existing ancestor. An entry that exists but cannot be followed (a dangling
// or unreadable link) is an error, never taken by its name.
func Resolve(path string) (string, error) {
	return resolve(path, true)
}

// ResolveLenient is Resolve for names that only describe a place, such as a
// rule's folder: an entry that cannot be followed is skipped and the nearest
// ancestor that can be is used.
func ResolveLenient(path string) (string, error) {
	return resolve(path, false)
}

func resolve(path string, strict bool) (string, error) {
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	missing := []string{}
	probe := absolute
	for {
		resolved, resolveErr := resolveExisting(probe)
		if resolveErr == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if strict {
			if _, statErr := os.Lstat(probe); statErr == nil {
				return "", resolveErr
			}
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", resolveErr
		}
		missing = append(missing, filepath.Base(probe))
		probe = parent
	}
}

// Within reports whether path is root or inside it, comparing spellings only.
func Within(path, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Covers reports whether path is root or inside it. path should already be
// resolved. When root exists the answer is file identity alone: some existing
// ancestor of path (path itself included) is the same file as root. Spelling
// never decides then, because a spelling match can name another file: on a
// case-sensitive folder on NTFS or APFS, "Notes" and "notes" are two folders
// that a case-folded comparison would take for one. Only a root that does not
// exist yet is compared by spelling, exactly, case included, since no file
// inside it exists to prove anything.
func Covers(root, path string) bool {
	return CoversWith(root, path, os.Stat)
}

// CoversWith is Covers with path's ancestors read by stat: StatLocal, for a
// path that has not been proven to lead nowhere it should not.
func CoversWith(root, path string, stat func(string) (os.FileInfo, error)) bool {
	if rootInfo, err := os.Stat(root); err == nil {
		return coveredByIdentity(rootInfo, path, stat)
	}
	resolvedRoot, err := ResolveLenient(root)
	if err != nil {
		return false
	}
	if rootInfo, err := os.Stat(resolvedRoot); err == nil {
		return coveredByIdentity(rootInfo, path, stat)
	}
	return withinExactly(path, root) || withinExactly(path, resolvedRoot)
}

func coveredByIdentity(rootInfo os.FileInfo, path string, stat func(string) (os.FileInfo, error)) bool {
	for current := filepath.Clean(path); ; current = filepath.Dir(current) {
		if info, err := stat(current); err == nil && os.SameFile(info, rootInfo) {
			return true
		}
		if filepath.Dir(current) == current {
			return false
		}
	}
}

// withinExactly is Within with every name compared exactly, case included,
// on every platform (filepath.Rel folds case on Windows).
func withinExactly(path, root string) bool {
	path, root = filepath.Clean(path), filepath.Clean(root)
	if path == root {
		return true
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(path, prefix)
}

// ErrUnsupported is FinalPath on a platform that cannot name an open file.
var ErrUnsupported = errors.ErrUnsupported

// FinalPath is the real path of the file f is open on, as the operating
// system reports it for the handle: whatever name was opened, this is where
// the file actually is (Linux /proc/self/fd, macOS F_GETPATH, Windows
// GetFinalPathNameByHandle).
func FinalPath(f *os.File) (string, error) {
	return finalPath(f)
}

// IsReparsePoint reports a Windows reparse point (a symlink, a junction or
// another surrogate). It is false on every other platform, where links are
// reported by their mode bits.
func IsReparsePoint(info os.FileInfo) bool {
	return isReparsePoint(info)
}
