package sandbox

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var projectNamespace = []string{
	"--die-with-parent", "--unshare-user", "--disable-userns",
	"--unshare-pid", "--unshare-ipc", "--proc", "/proc", "--dev", "/dev",
}

func projectRuntimeMounts() []projectMount {
	return append(runtimeMounts([]string{
		"/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
		"/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib32", "/usr/lib64", "/usr/libexec", "/usr/include",
		"/usr/local/bin", "/usr/local/lib", "/usr/local/include", "/usr/local/go",
		"/usr/share/ca-certificates", "/usr/local/share/ca-certificates", "/usr/share/git-core", "/usr/share/locale",
		"/usr/share/nodejs", "/usr/share/pkgconfig", "/usr/share/terminfo", "/usr/share/zoneinfo",
		"/etc/alternatives", "/etc/hosts", "/etc/ld.so.cache", "/etc/localtime",
		"/etc/nsswitch.conf", "/etc/resolv.conf", "/etc/ssl/certs",
	}), projectGoMounts()...)
}

func projectBwrapArgs(l launchSpec) ([]string, error) {
	out := slices.Clone(projectNamespace)
	mounts := make(map[string]string)
	for _, mount := range l.project.readOnly {
		mounts[mount.real] = "--ro-bind"
	}
	for _, root := range l.writeRoots() {
		// Mount ancestors before descendants, preserving read-only submounts
		// inside writable roots and writable submounts inside added roots.
		mounts[root] = "--bind"
	}
	roots := make([]string, 0, len(mounts))
	for root := range mounts {
		roots = append(roots, root)
	}
	sortParentsFirst(roots)
	for _, root := range roots {
		if belowAny([]string{"/dev", "/proc", "/sys"}, root) {
			return nil, errors.New("Project read root overlaps a kernel filesystem")
		}
		out = append(out, mounts[root], root, root)
	}
	aliased := make(map[string]bool)
	for _, mount := range l.project.readOnly {
		if mount.path != mount.real && !aliased[mount.path] && !belowAny(roots, mount.path) {
			out = append(out, "--symlink", mount.real, mount.path)
			aliased[mount.path] = true
		}
	}
	out, err := projectMasks(l, out, roots)
	if err != nil {
		return nil, err
	}
	return append(out, "--remount-ro", "/", "--"), nil
}

func projectMasks(l launchSpec, args, roots []string) ([]string, error) {
	candidates := make(map[string]string)
	for _, deny := range l.project.denied {
		path, err := filepath.EvalSymlinks(deny.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("resolve %s mask: %w", deny.Class, err)
		}
		for _, root := range roots {
			if destination, ok := maskDestination(root, path); ok {
				candidates[destination] = deny.Class
			}
		}
	}
	paths := make([]string, 0, len(candidates))
	for path := range candidates {
		paths = append(paths, path)
	}
	sortParentsFirst(paths)
	var masked []string
	var emptyFile string
	for _, path := range paths {
		if belowAny(masked, path) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("inspect %s mask: %w", candidates[path], err)
		}
		if info.IsDir() {
			args = append(args, "--perms", "0000", "--tmpfs", path, "--remount-ro", path)
		} else {
			if emptyFile == "" {
				emptyFile = filepath.Join(l.temp, ".gormlin-denied")
				file, err := os.OpenFile(emptyFile, os.O_CREATE|os.O_EXCL, 0)
				if err != nil {
					return nil, fmt.Errorf("create credential mask: %w", err)
				}
				if err := file.Close(); err != nil {
					return nil, fmt.Errorf("close credential mask: %w", err)
				}
				if info, err := os.Stat(emptyFile); err != nil || info.Mode().Perm() != 0 {
					return nil, errors.New("sandbox temp filesystem cannot enforce credential mask permissions")
				}
				// Keep the mask inode immutable at its source inside the temp mount.
				args = append(args, "--ro-bind", emptyFile, emptyFile)
			}
			args = append(args, "--ro-bind", emptyFile, path)
		}
		masked = append(masked, path)
	}
	return args, nil
}

// A Linux mount can use case-insensitive lookup (for example WSL's DrvFS).
// Rebase a protected path to the mounted spelling only when both prefixes
// resolve to the same directory. Bubblewrap then finds the path in its view.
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

func sortParentsFirst(paths []string) {
	slices.SortFunc(paths, func(a, b string) int {
		if byLength := cmp.Compare(len(a), len(b)); byLength != 0 {
			return byLength
		}
		return cmp.Compare(a, b)
	})
}

func belowAny(roots []string, path string) bool {
	return slices.ContainsFunc(roots, func(root string) bool { return within(root, path) })
}
