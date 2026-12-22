package tools

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// A credential location is known by where it is. Renaming a folder above it,
// or a link on the way to it, leaves the sign-in files under a path that is
// not on the list. A hard link to a credential file inside a moved folder is
// different: every open compares the file itself with the credential files,
// whatever its path is, so it stays refused under the new name.

// refuseCarrying refuses to move or remove entry, the folder or link at path,
// when a credential location is it, is inside it or is reached through it.
// With linksOnly, only when a link on the way to one would go: removing the
// sign-in files themselves shows them to no one.
func (b *ReadBoundary) refuseCarrying(entry fs.FileInfo, raw, path string, linksOnly bool) (ReadVerdict, bool) {
	if entry.Mode().IsRegular() {
		return ReadVerdict{}, false
	}
	class, err := b.carried(entry, linksOnly)
	if err != nil {
		return ReadVerdict{Path: path, PathClass: ReadPathUnresolvable, Rule: ReadRuleCredential,
			Cause:  "the folder was not compared with every credential location: " + err.Error(),
			Reason: readRefusalPrefix + "no credential locations, and " + quoted(raw) + " could not be shown not to hold one"}, true
	}
	if class == "" {
		return ReadVerdict{}, false
	}
	return carriedVerdict(raw, path, class, "a credential location ("+class+") is the entry, is inside it or is reached through it"), true
}

func carriedVerdict(raw, path, class, cause string) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: class, Rule: ReadRuleCredential, Cause: cause,
		Reason: readRefusalPrefix + "no credential locations, and " + quoted(raw) + " holds or leads to one (" + credentialClassWords(class) +
			"), whose files would be readable under another path if it were moved or removed"}
}

// carried is the class of a credential location entry is on the way to, by
// identity: every folder above the location and every link followed to it.
func (b *ReadBoundary) carried(entry fs.FileInfo, linksOnly bool) (string, error) {
	seen := map[string]bool{}
	for _, root := range b.credentials {
		ways := []string{root.path}
		for i := 0; i < len(ways); i++ {
			if seen[ways[i]] {
				continue
			}
			seen[ways[i]] = true
			link := false
			for current := ways[i]; ; current = filepath.Dir(current) {
				info, err := localFS.lstat(current)
				switch {
				case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR), errors.Is(err, pathid.ErrNetworkPath):
				case err != nil:
					return "", err
				default:
					if info.Mode()&fs.ModeSymlink != 0 || pathid.IsReparsePoint(info) {
						if target, err := os.Readlink(current); err == nil {
							link = true
							if !filepath.IsAbs(target) {
								target = filepath.Join(filepath.Dir(current), target)
							}
							ways = append(ways, filepath.Clean(target))
						}
					}
					if os.SameFile(info, entry) && (link || !linksOnly) {
						return root.class, nil
					}
				}
				if filepath.Dir(current) == current {
					break
				}
			}
		}
	}
	return "", nil
}

// placedCredential is a credential location that exists, as it was found.
type placedCredential struct {
	path, class string
	info        fs.FileInfo
}

func (b *ReadBoundary) placedCredentials() []placedCredential {
	var out []placedCredential
	seen := map[string]bool{}
	for _, root := range b.credentials {
		if seen[root.path] {
			continue
		}
		seen[root.path] = true
		if info, err := localFS.stat(root.path); err == nil {
			out = append(out, placedCredential{root.path, root.class, info})
		}
	}
	return out
}

// displaced is the class of a credential location that is no longer where it
// was. Asked right after a rename, it finds one that came under the moved
// entry after refuseCarrying looked.
func displaced(before []placedCredential) string {
	for _, placed := range before {
		if info, err := localFS.stat(placed.path); err != nil || !os.SameFile(info, placed.info) {
			return placed.class
		}
	}
	return ""
}

// RefuseUnlink refuses to delete the entry at path when it is, or holds, a
// link through which a credential location is known.
func (b *ReadBoundary) RefuseUnlink(path string) (ReadVerdict, bool) {
	info, err := localFS.lstat(path)
	if err != nil {
		return ReadVerdict{}, false // the deletion reports it
	}
	return b.refuseCarrying(info, path, path, true)
}
