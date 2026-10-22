//go:build !windows

package providerhost

// The macOS/Linux half of the prerequisite-executable location list in
// contracts/catalog/credential-discovery.v1.md (2026-09-22 additive rows): each
// PATH entry, the usual system and Homebrew binary directories, the npm and volta
// global prefixes, the nvm per-version bin directories, and the documented Claude
// Code installer locations ~/.local/bin and ~/.claude/local. The list is
// host-owned and fixed; no surface names, accepts, or supplies an entry of it.

import "os"

// nodeToolSearchDirectories is the list, in search order. PATH comes first
// because the path this search reports is the one a later command would launch.
func nodeToolSearchDirectories() []string {
	seen := make(map[string]struct{}, codexSearchDirectoryLimit)
	out := make([]string, 0, codexSearchDirectoryLimit)
	out = pathListDirectories(out, seen)
	home := homeDirectory()
	for _, entry := range []string{
		"/usr/local/bin",
		"/opt/homebrew/bin",
		"/opt/homebrew/opt/node/bin",
		"/usr/bin",
		join(home, ".local", "bin"),
		join(home, ".claude", "local"),
		join(home, ".npm-global", "bin"),
		join(home, ".volta", "bin"),
	} {
		out = appendSearchDirectory(out, seen, entry)
	}
	for _, entry := range nvmShimDirectories(home) {
		out = appendSearchDirectory(out, seen, entry)
	}
	return out
}

// launchableExecutable is presence only, and follows a symlink because on these
// filesystems a global npm CLI in a bin directory is routinely a link into the
// package's own lib directory. It reports an existing regular file with an
// execute bit; it never opens the file or reads a byte of it.
func launchableExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}

// nodeExecutableNames, npmExecutableNames, and claudeExecutableNames are the file
// names this host recognizes for each program.
func nodeExecutableNames() []string { return []string{"node"} }

func npmExecutableNames() []string { return []string{"npm"} }

func claudeExecutableNames() []string { return []string{"claude"} }
