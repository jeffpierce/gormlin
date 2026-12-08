package pathid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrNetworkPath is a path, or a link on the way to it, that leads to a
// network location. It is refused before anything there is opened: opening a
// Windows share sends the user's sign-in to whoever runs it.
var ErrNetworkPath = errors.New("the path leads to a network location, which is not opened")

// errTooManyLinks is a chain of links too long to follow (likely a loop).
var errTooManyLinks = errors.New("too many links to follow")

// ResolveLocal is Resolve for a path that will be opened for a read the
// operator has not seen. Every link and junction on the way is read without
// being followed, one name at a time from the volume root; a link whose
// target is a network location stops the walk with ErrNetworkPath before
// anything at that location is contacted. Only a path whose every hop is
// local is then resolved as Resolve does. Where a platform cannot reach a
// network share by following a link, this is Resolve.
func ResolveLocal(path string) (string, error) {
	if localOps == nil {
		return Resolve(path)
	}
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	walked, err := walkLinks(absolute, *localOps)
	if err != nil {
		return "", err
	}
	return Resolve(walked)
}

// linkOps are the file-system reads walkLinks makes; tests give it a fake.
type linkOps struct {
	lstat    func(string) (fs.FileInfo, error)
	readlink func(string) (string, error)
	// isNetwork reports a target that names a network location.
	isNetwork func(string) bool
}

// walkLinks follows the links on path one name at a time, never letting the
// operating system follow one on its own, and refuses a hop to a network
// location. An entry that is a symlink but cannot be read is an error; an
// irregular entry whose target cannot be read (a cloud placeholder, say) is
// data in place, not a redirection. A name that does not exist ends the walk:
// nothing below it exists to lead anywhere.
func walkLinks(path string, ops linkOps) (string, error) {
	for hops := 0; hops <= 64; hops++ {
		volume := filepath.VolumeName(path)
		names := strings.Split(strings.Trim(path[len(volume):], `/\`), string(filepath.Separator))
		current := volume + string(filepath.Separator)
		redirected := false
		for i, name := range names {
			if name == "" {
				continue
			}
			next := filepath.Join(current, name)
			info, err := ops.lstat(next)
			if errors.Is(err, fs.ErrNotExist) {
				return path, nil
			}
			if err != nil {
				return "", err
			}
			if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				target, readErr := ops.readlink(next)
				if readErr != nil {
					if info.Mode()&fs.ModeSymlink != 0 {
						return "", readErr
					}
				} else {
					if !filepath.IsAbs(target) && filepath.VolumeName(target) == "" && !strings.HasPrefix(target, `\`) {
						target = filepath.Join(filepath.Dir(next), target)
					}
					if ops.isNetwork(target) {
						return "", &os.PathError{Op: "follow", Path: next, Err: ErrNetworkPath}
					}
					path = filepath.Clean(filepath.Join(append([]string{target}, names[i+1:]...)...))
					redirected = true
					break
				}
			}
			current = next
		}
		if !redirected {
			return path, nil
		}
	}
	return "", &os.PathError{Op: "follow", Path: path, Err: errTooManyLinks}
}
