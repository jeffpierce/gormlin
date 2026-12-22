package sandbox

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// projectView is the file tree a Project command sees, as bubblewrap
// arguments for each path. Parents are mounted before what lies in them.
type projectView struct {
	modes  map[string]string   // granted folders: --bind or --ro-bind
	steps  map[string][]string // everything else that is mounted
	frozen map[string]bool     // read-only folders shown as they are at the start
	absent map[string]bool     // entries of frozen folders that are left out
	holds  []func()
	// emptyFile covers a protected file.
	emptyFile string
}

// owner is the granted folder path lies in: the innermost one decides whether
// a command could write there.
func (v *projectView) owner(path string) string {
	owner := ""
	for root := range v.modes {
		if within(root, path) && len(root) > len(owner) {
			owner = root
		}
	}
	return owner
}

// keep makes the folders above path mount points. The kernel refuses to
// rename, replace or remove a mount point (EBUSY), and everything else works
// in it as before.
func (v *projectView) keep(root, path string) {
	for _, dir := range FoldersAbove(root, path) {
		if _, granted := v.modes[dir]; !granted && v.steps[dir] == nil {
			v.steps[dir] = []string{"--bind", dir, dir}
		}
	}
}

// protect closes one place. In a folder a command may write, the place also
// has to exist to be covered, so an empty folder holds it when nothing is
// there (project_hold_linux.go). In a read-only folder the folder around it is
// shown as it is now, so what appears or changes there later stays unseen.
func (v *projectView) protect(l launchSpec, path string) error {
	owner, held := v.owner(path), false
	if owner != "" && v.modes[owner] == "--bind" {
		release, ours, err := holdPlace(owner, path)
		if err != nil {
			return err
		}
		v.holds, held = append(v.holds, release), ours
		v.keep(owner, path)
	} else if owner != "" && owner != path {
		v.freeze(filepath.Dir(FirstMissing(path)))
	}
	return v.cover(l, path, held)
}

// cover puts something empty on top of path.
func (v *projectView) cover(l launchSpec, path string, held bool) error {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return nil
	case err != nil:
		return err
	case held:
		v.steps[path] = []string{"--perms", "0555", "--tmpfs", path, "--remount-ro", path}
	case info.IsDir():
		v.steps[path] = []string{"--perms", "0000", "--tmpfs", path, "--remount-ro", path}
	default:
		if err := v.coverFile(l); err != nil {
			return err
		}
		v.steps[path] = []string{"--ro-bind", v.emptyFile, path}
	}
	return nil
}

func (v *projectView) coverFile(l launchSpec) error {
	if v.emptyFile != "" {
		return nil
	}
	path := filepath.Join(l.temp, ".gormlin-denied")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL, 0)
	if err != nil {
		return fmt.Errorf("create credential mask: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close credential mask: %w", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0 {
		return errors.New("sandbox temp filesystem cannot enforce credential mask permissions")
	}
	// Keep the mask inode immutable at its source inside the temp mount.
	v.emptyFile, v.steps[path] = path, []string{"--ro-bind", path, path}
	return nil
}

func (v *projectView) freeze(dir string) {
	for info, err := os.Stat(dir); err == nil && !info.IsDir(); info, err = os.Stat(dir) {
		dir = filepath.Dir(dir)
	}
	if v.owner(dir) != "" {
		v.frozen[dir] = true
	}
}

// leaveOut shows the folder around path without it.
func (v *projectView) leaveOut(path string) {
	dir := filepath.Dir(path)
	owner := v.owner(path)
	if _, err := os.Lstat(path); err != nil || owner == "" || owner == path || v.modes[owner] != "--ro-bind" {
		return
	}
	if folder, err := os.Open(dir); err == nil { // a folder this user cannot list is closed already
		folder.Close()
		v.absent[path] = true
		v.freeze(dir)
	}
}

// closeTarget closes what a link among the sign-in places leads to, where it
// is. Among the programs it is covered and the folder around it left as it is:
// that can be as large as /nix/store.
func (v *projectView) closeTarget(l launchSpec, path string) error {
	switch owner := v.owner(path); {
	case owner == "" || owner == path:
		return nil
	case v.modes[owner] == "--bind":
		return v.protect(l, path)
	}
	return v.cover(l, path, false)
}

// maxFrozen keeps the arguments below bubblewrap's own limit of 9000.
const maxFrozen = 2500

// args lists the mounts, parents first.
func (v *projectView) args() ([]string, error) {
	for dir := range v.frozen {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("list the folder around a protected location: %w", err)
		}
		if len(entries) > maxFrozen {
			return nil, fmt.Errorf("%s holds the place of a protected location among more than %d entries, too many to show without it; add a folder inside it instead", dir, maxFrozen)
		}
		step := []string{"--perms", "0755", "--tmpfs", dir}
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			if v.absent[path] || v.modes[path] != "" || v.steps[path] != nil || v.frozen[path] {
				continue
			}
			if entry.Type()&fs.ModeSymlink != 0 {
				if target, err := os.Readlink(path); err == nil {
					step = append(step, "--symlink", target, path)
				}
				continue
			}
			step = append(step, "--ro-bind-try", path, path)
		}
		v.steps[dir] = step
	}
	var paths []string
	for path := range v.modes {
		if v.steps[path] == nil {
			v.steps[path] = []string{v.modes[path], path, path}
		}
	}
	for path := range v.steps {
		paths = append(paths, path)
	}
	sortParentsFirst(paths)
	var out, closed []string
	for _, path := range paths {
		if belowAny(closed, path) {
			continue
		}
		step := v.steps[path]
		if slices.Contains(step, "--remount-ro") {
			closed = append(closed, path)
		}
		out = append(out, step...)
	}
	for _, path := range paths {
		if v.frozen[path] && !belowAny(closed, path) {
			out = append(out, "--remount-ro", path)
		}
	}
	return out, nil
}

// maskDestination: a Linux mount can use case-insensitive lookup (for example
// WSL's DrvFS). Rebase a protected path to the mounted spelling only when both
// prefixes resolve to the same directory. Bubblewrap then finds the path in
// its view.
func maskDestination(root, path string) (string, bool) {
	if within(root, path) || within(path, root) {
		return path, true
	}
	if destination, ok := rebaseCaseAlias(root, path); ok {
		return destination, true
	}
	_, ok := rebaseCaseAlias(path, root)
	return root, ok
}

func rebaseCaseAlias(root, path string) (string, bool) {
	if !within(strings.ToLower(root), strings.ToLower(path)) {
		return "", false
	}
	for prefix := path; prefix != string(filepath.Separator); prefix = filepath.Dir(prefix) {
		if strings.EqualFold(root, prefix) {
			a, aErr := os.Stat(root)
			b, bErr := os.Stat(prefix)
			if aErr != nil || bErr != nil || !os.SameFile(a, b) {
				return "", false
			}
			rel, err := filepath.Rel(prefix, path)
			return filepath.Join(root, rel), err == nil
		}
	}
	return "", false
}
