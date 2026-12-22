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
// ErrPathChanged means a directory opened by the hop walk was replaced.
var ErrPathChanged = errors.New("a directory changed while opening the path")

var errTooManyLinks = errors.New("too many links to follow")

// The Local functions are for a path that will be read for someone the
// operator has not seen. Where a link can lead the operating system to a
// network share on its own (Windows), the path is never handed to the
// operating system whole: it is walked from its volume's root one entry at a
// time, each entry opened through the folder handle before it without
// following it. A link or junction is read from that folder, and its target
// is refused if it names a network location, before anything there is
// opened; otherwise the walk goes on at the target. What is finally
// opened, resolved or read is the entry the walk proved, through the handle it
// holds, never the name again. Where following a link cannot reach a network
// share on its own, these are the plain calls.

// ResolveLocal is Resolve, with every hop proven local as it is followed.
func ResolveLocal(path string) (string, error) { return resolveLocal(path, localHops) }

// OpenLocal is os.Open, with every hop proven local as it is followed.
func OpenLocal(path string) (*os.File, error) { return openLocal(path, localHops) }

// OpenRootLocal is os.OpenRoot, with every hop proven local as it is followed.
func OpenRootLocal(path string) (*os.Root, error) { return openRootLocal(path, localHops) }

// StatLocal is os.Stat, with every hop proven local as it is followed.
func StatLocal(path string) (fs.FileInfo, error) { return statLocal(path, localHops) }

// LstatLocal is os.Lstat, with every hop to the entry's folder proven local
// as it is followed; the entry itself is not followed.
func LstatLocal(path string) (fs.FileInfo, error) { return lstatLocal(path, localHops) }

// hopDir is a folder held open. Every read through it names one entry of the
// folder, relative to its handle; nothing below the entry is followed.
type hopDir interface {
	Lstat(name string) (fs.FileInfo, error)
	Readlink(name string) (string, error)
	OpenDir(name string, expected fs.FileInfo) (hopDir, error)
	Open(name string) (*os.File, error)
	// Final is the operating system's own path for the folder's handle.
	Final() (string, error)
	Close() error
}

// hopOps are what the walk needs from a file system; tests give it a fake.
type hopOps struct {
	// openVolume opens the root folder of a volume ("" where there are none).
	openVolume func(volume string) (hopDir, error)
	// isNetwork reports a link target that names a network location.
	isNetwork func(string) bool
}

// linkTarget places a link's target: an absolute target as it is, a
// root-relative one (\x) on the link's volume, a relative one beside the link.
// A target relative to another drive's current folder (D:x) names no fixed
// place and is not followed.
func linkTarget(volume, parent, target string) (string, error) {
	switch {
	case filepath.IsAbs(target):
		return target, nil
	case filepath.VolumeName(target) != "":
		return "", errors.New("the link names a place relative to another drive's current folder")
	case strings.HasPrefix(target, `\`) || strings.HasPrefix(target, "/"):
		return volume + target, nil
	}
	return filepath.Join(parent, target), nil
}

func absolute(path string) (string, error) { return filepath.Abs(filepath.Clean(path)) }

func resolveLocal(path string, ops *hopOps) (string, error) {
	if ops == nil {
		return Resolve(path)
	}
	path, err := absolute(path)
	if err != nil {
		return "", err
	}
	end, err := walkHops(path, ops)
	if err != nil {
		return "", err
	}
	defer end.dir.Close()
	return end.final()
}

func openLocal(path string, ops *hopOps) (*os.File, error) {
	if ops == nil {
		return os.Open(path)
	}
	path, err := absolute(path)
	if err != nil {
		return nil, err
	}
	end, err := walkHops(path, ops)
	if err != nil {
		return nil, err
	}
	defer end.dir.Close()
	if len(end.missing) > 0 {
		return nil, &os.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	return end.open(path)
}

func openRootLocal(path string, ops *hopOps) (*os.Root, error) {
	if ops == nil {
		return os.OpenRoot(path)
	}
	path, err := absolute(path)
	if err != nil {
		return nil, err
	}
	end, err := walkHops(path, ops)
	if err != nil {
		return nil, err
	}
	held, ok := end.dir.(*rootDir)
	switch {
	case len(end.missing) > 0:
		err = fs.ErrNotExist
	case end.name != "":
		err = errors.New("not a directory")
	case !ok:
		err = errors.New("the walk holds no folder handle to open")
	}
	if err != nil {
		_ = end.dir.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return held.root, nil
}

func statLocal(path string, ops *hopOps) (fs.FileInfo, error) {
	if ops == nil {
		return os.Stat(path)
	}
	path, err := absolute(path)
	if err != nil {
		return nil, err
	}
	end, err := walkHops(path, ops)
	if err != nil {
		return nil, err
	}
	defer end.dir.Close()
	if len(end.missing) > 0 {
		return nil, &os.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
	}
	return end.stat()
}

func lstatLocal(path string, ops *hopOps) (fs.FileInfo, error) {
	if ops == nil {
		return os.Lstat(path)
	}
	path, err := absolute(path)
	if err != nil {
		return nil, err
	}
	parent, name := filepath.Dir(path), filepath.Base(path)
	if parent == path {
		return statLocal(path, ops)
	}
	end, err := walkHops(parent, ops)
	if err != nil {
		return nil, err
	}
	defer end.dir.Close()
	switch {
	case len(end.missing) > 0:
		return nil, &os.PathError{Op: "lstat", Path: path, Err: fs.ErrNotExist}
	case end.name != "":
		return nil, &os.PathError{Op: "lstat", Path: path, Err: errors.New("not a directory")}
	}
	return end.dir.Lstat(name)
}
