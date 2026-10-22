//go:build !windows

package providerhost

// The macOS/Linux half of the fixed location list in
// contracts/catalog/provider-native-enrollment.v1.md: each PATH entry,
// /usr/local/bin, /opt/homebrew/bin, ~/.local/bin, ~/.npm-global/bin, the nvm
// and volta shim directories, and ~/.codex. The list is host-owned and fixed; no
// surface names, accepts or displays an entry of it.

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// codexNVMVersionLimit bounds how many installed Node versions this search will
// look through, newest names last, so a long nvm history cannot unbound the walk.
const codexNVMVersionLimit = 24

// codexSearchDirectories is the list, in search order.
func codexSearchDirectories() []string {
	seen := make(map[string]struct{}, codexSearchDirectoryLimit)
	out := make([]string, 0, codexSearchDirectoryLimit)
	out = pathListDirectories(out, seen)
	home := homeDirectory()
	for _, entry := range []string{
		"/usr/local/bin",
		"/opt/homebrew/bin",
		"/usr/bin",
		join(home, ".local", "bin"),
		join(home, ".npm-global", "bin"),
		join(home, ".volta", "bin"),
		join(home, ".codex"),
		join(home, ".codex", "bin"),
	} {
		out = appendSearchDirectory(out, seen, entry)
	}
	if runtime.GOOS == "darwin" {
		for _, app := range []string{"/Applications/Codex.app", join(home, "Applications", "Codex.app")} {
			out = appendSearchDirectory(out, seen, filepath.Join(app, "Contents", "Resources"))
		}
	}
	for _, entry := range nvmShimDirectories(home) {
		out = appendSearchDirectory(out, seen, entry)
	}
	return out
}

// homeDirectory prefers the resolved user home and falls back to HOME, so an
// unusual environment degrades to fewer candidates rather than to a guess.
func homeDirectory() string {
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return home
	}
	return os.Getenv("HOME")
}

// join returns "" for an unset root so an absent home never produces a relative
// or bogus candidate directory.
func join(root string, parts ...string) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

// nvmShimDirectories lists ~/.nvm/versions/node/*/bin in name order, bounded.
func nvmShimDirectories(home string) []string {
	root := join(home, ".nvm", "versions", "node")
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) > codexNVMVersionLimit {
		names = names[len(names)-codexNVMVersionLimit:]
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, filepath.Join(root, name, "bin"))
	}
	return out
}

// codexExecutableNames are the file names this host recognizes as Codex in a
// searched directory.
func codexExecutableNames() []string {
	return []string{"codex", "codex.js"}
}

// resolveCodexCandidate turns one found candidate into the path to pin, plus the
// reason for the candidate log. A symlink is followed to its real file, and a
// shell wrapper is never the pinned value: the Node script or real executable
// behind it is.
func resolveCodexCandidate(path string) (string, codexResolution) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", codexUnresolvedLink
	}
	real = filepath.Clean(real)
	if !filepath.IsAbs(real) || !regularFile(real) {
		return "", codexUnresolvedFile
	}
	info, err := os.Lstat(real)
	if err != nil {
		return "", codexUnresolvedFile
	}
	if shellWrapper(real) {
		for _, target := range wrapperTargets(real) {
			if resolved, ok := finalCodexTarget(target); ok {
				return resolved, codexResolvedWrapper
			}
		}
		return "", codexUnresolvedWrapper
	}
	if info.Mode().Perm()&0o111 == 0 {
		return "", codexUnresolvedPermission
	}
	return real, codexResolvedExecutable
}

// shellWrapper reports the "#!" of an interpreted wrapper, read as two bytes so a
// native binary is never scanned as text.
func shellWrapper(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	header := make([]byte, 2)
	read, err := file.Read(header)
	return err == nil && read == 2 && header[0] == '#' && header[1] == '!'
}

// nativeSibling reports whether this sibling of a resolved Node script is an
// executable platform binary of the same package.
func nativeSibling(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	return filepath.Ext(path) == ""
}

// searchDirectoryKey keeps case, because these filesystems do.
func searchDirectoryKey(path string) string { return path }

// samePath compares two already cleaned absolute paths.
func samePath(left, right string) bool {
	return filepath.Clean(left) == filepath.Clean(right)
}
