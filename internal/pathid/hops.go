package pathid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// hopEnd is where a walk stopped: holding dir open, at the entry name inside
// it (empty when dir is itself the end), with the names below that do not
// exist yet. info is the metadata name was seen with. path is the walked path,
// links followed, as spelled.
type hopEnd struct {
	dir     hopDir
	name    string
	info    fs.FileInfo
	missing []string
	path    string
}

// open opens the end of a walk that reached one, and proves it is the entry
// the walk saw.
func (e hopEnd) open(path string) (*os.File, error) {
	if e.name == "" {
		return e.dir.Open(".")
	}
	file, err := e.dir.Open(e.name)
	if err != nil {
		return nil, err
	}
	if info, err := file.Stat(); err != nil || !os.SameFile(info, e.info) {
		_ = file.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: errors.Join(ErrPathChanged, err)}
	}
	return file, nil
}

func (e hopEnd) stat() (fs.FileInfo, error) {
	if e.name != "" {
		return e.info, nil
	}
	self, err := e.dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer self.Close()
	return self.Stat()
}

// final is the operating system's own path for the end of the walk.
func (e hopEnd) final() (string, error) {
	folder, err := e.dir.Final()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{folder, e.name}, e.missing...)...), nil
}

// hopWalk is a walk one entry at a time through folder handles. It holds every
// folder on the way open, so the ".." of a link's target is the folder the
// walk came through, whatever the names lead to by then.
type hopWalk struct {
	ops     *hopOps
	stack   []hopDir // from the volume's root to where the walk is
	volume  string
	current string
	hops    int
}

// walkHops walks path from its volume's root. A missing caller-supplied suffix
// is allowed once every followed link's target has been reached.
func walkHops(path string, ops *hopOps) (hopEnd, error) {
	path = filepath.Clean(path)
	w := &hopWalk{ops: ops}
	names, err := w.start(path)
	if err != nil {
		return hopEnd{}, err
	}
	return w.run(names, len(names))
}

// walkFrom walks to where the entry name of the open folder dir leads: from
// that folder itself, not from what its path leads to by now. The folders
// above it are opened first, and the walk goes on only if they lead to dir.
func walkFrom(dir *os.Root, name string, ops *hopOps) (hopEnd, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return hopEnd{}, &os.PathError{Op: "follow", Path: name, Err: fs.ErrInvalid}
	}
	held := &rootDir{root: dir}
	path, err := held.Final()
	if err != nil {
		return hopEnd{}, err
	}
	w := &hopWalk{ops: ops}
	names, err := w.start(path)
	if err != nil {
		return hopEnd{}, err
	}
	file, _, _, err := w.follow(names, 0)
	if err != nil {
		w.close()
		return hopEnd{}, err
	}
	reached, err := w.top().Lstat(".")
	want, wantErr := held.Lstat(".")
	if err != nil || wantErr != nil || file != "" || !os.SameFile(reached, want) {
		w.close()
		return hopEnd{}, &os.PathError{Op: "follow", Path: filepath.Join(path, name), Err: errors.Join(ErrPathChanged, err, wantErr)}
	}
	return w.run([]string{name}, 0)
}

func (w *hopWalk) top() hopDir { return w.stack[len(w.stack)-1] }

func (w *hopWalk) close() {
	for _, dir := range w.stack {
		_ = dir.Close()
	}
	w.stack = nil
}

// start begins again at the root of path's volume and returns path's names.
func (w *hopWalk) start(path string) ([]string, error) {
	w.close()
	volume := filepath.VolumeName(path)
	dir, err := w.ops.openVolume(volume)
	if err != nil {
		return nil, err
	}
	w.stack, w.volume, w.current = []hopDir{dir}, volume, volume+string(filepath.Separator)
	return splitNames(path[len(volume):]), nil
}

func splitNames(path string) []string {
	names := []string{}
	for _, name := range strings.Split(strings.Trim(path, `/\`), string(filepath.Separator)) {
		if name != "" && name != "." {
			names = append(names, name)
		}
	}
	return names
}

// run follows names and hands over the folder the walk ends in.
func (w *hopWalk) run(names []string, optionalTail int) (hopEnd, error) {
	name, info, missing, err := w.follow(names, optionalTail)
	if err != nil {
		w.close()
		return hopEnd{}, err
	}
	end := hopEnd{dir: w.top(), name: name, info: info, missing: missing,
		path: filepath.Join(append([]string{w.current, name}, missing...)...)}
	w.stack = w.stack[:len(w.stack)-1]
	w.close()
	return end, nil
}

// follow walks names one entry at a time. A link, junction or other reparse
// point is read from the folder that holds it; a target that names a network
// location ends the walk with ErrNetworkPath. An absolute target starts again
// from its volume's root, and a relative one goes on from the folder that
// holds the link. An irregular entry whose target cannot be read (a cloud
// placeholder, say) is data in place, not a redirection; a symlink that cannot
// be read is an error, never taken by its name.
func (w *hopWalk) follow(names []string, optionalTail int) (string, fs.FileInfo, []string, error) {
	for len(names) > 0 {
		name, rest := names[0], names[1:]
		if name == ".." {
			if len(w.stack) > 1 {
				_ = w.top().Close()
				w.stack, w.current = w.stack[:len(w.stack)-1], filepath.Dir(w.current)
			}
			names = rest
			continue
		}
		entry := filepath.Join(w.current, name)
		info, err := w.top().Lstat(name)
		if errors.Is(err, fs.ErrNotExist) && len(names) <= optionalTail {
			return "", nil, names, nil
		}
		if err != nil {
			return "", nil, nil, err
		}
		if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 || isReparsePoint(info) {
			target, err := w.top().Readlink(name)
			if err != nil && info.Mode()&fs.ModeSymlink != 0 {
				return "", nil, nil, err
			}
			if err == nil {
				if names, err = w.redirect(target, entry, rest); err != nil {
					return "", nil, nil, &os.PathError{Op: "follow", Path: entry, Err: err}
				}
				optionalTail = min(optionalTail, len(rest))
				continue
			}
		}
		if len(rest) == 0 && !info.IsDir() {
			return name, info, nil, nil
		}
		sub, err := w.top().OpenDir(name, info)
		if err != nil {
			return "", nil, nil, err
		}
		w.stack, w.current, names = append(w.stack, sub), entry, rest
	}
	return "", nil, nil, nil
}

// redirect is the names to walk for a link's target and what follows it.
func (w *hopWalk) redirect(target, entry string, rest []string) ([]string, error) {
	if w.hops++; w.hops > 64 {
		return nil, errTooManyLinks
	}
	place, err := linkTarget(w.volume, w.current, target)
	if err != nil {
		return nil, err
	}
	if w.ops.isNetwork(place) {
		return nil, ErrNetworkPath
	}
	names := splitNames(filepath.Clean(target))
	if filepath.IsAbs(target) || strings.HasPrefix(target, `\`) || strings.HasPrefix(target, "/") {
		if names, err = w.start(filepath.Clean(place)); err != nil {
			return nil, err
		}
	}
	return append(names, rest...), nil
}
