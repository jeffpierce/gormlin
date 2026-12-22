package sandbox

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// A command gets a session of its own, so it has no terminal: it could
// otherwise type into the one Gormlin was started from (TIOCSTI), and that
// shell would run it outside the sandbox.
var projectNamespace = []string{
	"--die-with-parent", "--new-session", "--unshare-user", "--disable-userns",
	"--unshare-pid", "--unshare-ipc", "--proc", "/proc", "--dev", "/dev",
}

// projectRuntimeMounts are the installed programs, as they are, and what they
// read from /etc. systemSignIns says what is left out. The files named one by
// one are often links to a place outside these folders.
func projectRuntimeMounts() []projectMount {
	return append(runtimeMounts([]string{
		"/usr", "/opt", "/etc", "/nix/store", "/run/current-system", "/home/linuxbrew/.linuxbrew",
		"/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
		"/etc/hosts", "/etc/localtime", "/etc/nsswitch.conf", "/etc/resolv.conf",
	}), projectGoMounts()...)
}

func projectBwrapArgs(l launchSpec) (_ []string, release func(), err error) {
	v := projectView{modes: map[string]string{}, steps: map[string][]string{}, frozen: map[string]bool{}, absent: map[string]bool{}}
	release = func() {
		for _, letGo := range v.holds {
			letGo()
		}
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	for _, mount := range l.project.readOnly {
		v.modes[mount.real] = "--ro-bind"
	}
	for _, root := range l.writeRoots() {
		// A writable folder may lie inside a read-only one and the reverse.
		v.modes[root] = "--bind"
	}
	for root := range v.modes {
		if belowAny([]string{"/dev", "/proc", "/sys"}, root) {
			return nil, release, errors.New("Project read root overlaps a kernel filesystem")
		}
	}
	for root, mode := range v.modes {
		if outer := v.owner(filepath.Dir(root)); mode == "--ro-bind" && outer != "" && v.modes[outer] == mode {
			delete(v.modes, root)
		}
	}
	if v.modes["/tmp"] == "" {
		private := filepath.Join(l.temp, "tmp")
		if err := os.MkdirAll(private, 0o700); err != nil {
			return nil, release, fmt.Errorf("create the command's own /tmp: %w", err)
		}
		v.steps["/tmp"] = []string{"--bind", private, "/tmp"}
	}
	if err := v.closeAll(l); err != nil {
		return nil, release, err
	}
	mounts, err := v.args()
	if err != nil {
		return nil, release, err
	}
	out := append(slices.Clone(projectNamespace), mounts...)
	links := map[string]bool{}
	for _, mount := range l.project.readOnly {
		if mount.path != mount.real && !links[mount.path] && v.owner(mount.path) == "" {
			out = append(out, "--symlink", mount.real, mount.path)
			links[mount.path] = true
		}
	}
	return append(out, "--remount-ro", "/", "--"), release, nil
}

// closeAll places what a command may not reach on top of what it may.
func (v *projectView) closeAll(l launchSpec) error {
	for _, path := range l.project.noWrite {
		release, _, err := holdPlace(l.workspace, path)
		if err != nil {
			return fmt.Errorf("hold a folder a rule keeps from being written: %w", err)
		}
		v.holds = append(v.holds, release)
		v.keep(l.workspace, path)
		v.modes[path] = "--ro-bind"
	}
	for _, path := range systemSignInPlaces(l.project.added) {
		if isSystemSignIn(path) {
			v.leaveOut(path)
		} else if err := v.closeTarget(l, path); err != nil {
			return fmt.Errorf("close what a sign-in place of the system leads to: %w", err)
		}
	}
	classes := make(map[string]string)
	for _, deny := range l.project.denied {
		path, err := pathid.ResolveLenient(deny.Path)
		if err != nil {
			return fmt.Errorf("resolve %s mask: %w", deny.Class, err)
		}
		for root := range v.modes {
			if destination, ok := maskDestination(root, path); ok {
				classes[destination] = deny.Class
			}
		}
	}
	paths := make([]string, 0, len(classes))
	for path := range classes {
		paths = append(paths, path)
	}
	sortParentsFirst(paths)
	var closed []string
	for _, path := range paths {
		if belowAny(closed, path) {
			continue
		}
		if err := v.protect(l, path); err != nil {
			return fmt.Errorf("close a protected %s location: %w", classes[path], err)
		}
		closed = append(closed, path)
	}
	return nil
}

func sortParentsFirst(paths []string) {
	slices.SortFunc(paths, func(a, b string) int {
		if byLength := cmp.Compare(len(a), len(b)); byLength != 0 {
			return byLength
		}
		return cmp.Compare(a, b)
	})
}
