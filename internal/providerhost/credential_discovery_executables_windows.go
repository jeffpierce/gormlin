//go:build windows

package providerhost

// The Windows half of the prerequisite-executable location list in
// contracts/catalog/credential-discovery.v1.md (2026-09-22 additive rows): each
// PATH entry, the npm global prefix %APPDATA%\npm, the nvm-windows symlink and
// install roots, the Node.js MSI directories under Program Files, the documented
// Claude Code installer locations, and the scoop/chocolatey shim directories. The
// list is host-owned and fixed: no surface names, accepts, or supplies an entry
// of it, because the operator rule is that the app finds machine facts itself.

import "os"

// nodeToolSearchDirectories is the list, in search order. PATH comes first
// because a working `npm` on this machine is almost always a PATH entry, and the
// path this search reports is the one a later command would actually launch.
func nodeToolSearchDirectories() []string {
	seen := make(map[string]struct{}, codexSearchDirectoryLimit)
	out := make([]string, 0, codexSearchDirectoryLimit)
	out = pathListDirectories(out, seen)
	appData := os.Getenv("APPDATA")
	localAppData := os.Getenv("LOCALAPPDATA")
	userProfile := os.Getenv("USERPROFILE")
	programData := os.Getenv("ProgramData")
	for _, entry := range []string{
		// npm's Windows global prefix, where `npm install -g` puts a CLI's shims.
		join(appData, "npm"),
		// nvm-windows: the active-version symlink first, then its install root.
		os.Getenv("NVM_SYMLINK"),
		os.Getenv("NVM_HOME"),
		join(appData, "nvm"),
		// Node.js installed from the official Windows installer.
		join(os.Getenv("ProgramFiles"), "nodejs"),
		join(os.Getenv("ProgramFiles(x86)"), "nodejs"),
		join(localAppData, "Programs", "nodejs"),
		// Claude Code's own installer locations: the native install writes
		// ~/.local/bin, and a migrated local install lives in ~/.claude/local.
		join(userProfile, ".local", "bin"),
		join(userProfile, ".claude", "local"),
		join(localAppData, "Programs", "claude"),
		// The two Windows package managers that shim a global npm CLI.
		join(os.Getenv("SCOOP"), "shims"),
		join(userProfile, "scoop", "shims"),
		join(os.Getenv("SCOOP_GLOBAL"), "shims"),
		join(programData, "scoop", "shims"),
		join(os.Getenv("ChocolateyInstall"), "bin"),
		join(programData, "chocolatey", "bin"),
	} {
		out = appendSearchDirectory(out, seen, entry)
	}
	return out
}

// launchableExecutable is presence only: an existing regular file this host could
// hand to the process launcher. Lstat is deliberate, matching regularFile: a
// Windows shim is a real file, not a symlink, so a symlink here is not a program
// this search will report.
func launchableExecutable(path string) bool { return regularFile(path) }

// nodeExecutableNames, npmExecutableNames, and claudeExecutableNames are the file
// names this host recognizes for each program. The order is the order the host
// would prefer to launch: a real executable before a shim, and the shim that
// Windows itself resolves for a bare name before its alternatives.
func nodeExecutableNames() []string { return []string{"node.exe"} }

func npmExecutableNames() []string { return []string{"npm.cmd", "npm.exe", "npm.bat"} }

func claudeExecutableNames() []string { return []string{"claude.exe", "claude.cmd", "claude.bat"} }
