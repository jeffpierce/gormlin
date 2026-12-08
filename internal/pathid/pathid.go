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
// resolved. root is resolved here, and when the spellings disagree the
// decision falls to file identity: some existing ancestor of path is the same
// file as root.
func Covers(root, path string) bool {
	if Within(path, root) {
		return true
	}
	resolvedRoot, err := ResolveLenient(root)
	if err != nil {
		return false
	}
	if Within(path, resolvedRoot) {
		return true
	}
	rootInfo, err := os.Stat(resolvedRoot)
	if err != nil {
		return false
	}
	for current := filepath.Clean(path); ; current = filepath.Dir(current) {
		if info, statErr := os.Stat(current); statErr == nil && os.SameFile(info, rootInfo) {
			return true
		}
		if filepath.Dir(current) == current {
			return false
		}
	}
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
