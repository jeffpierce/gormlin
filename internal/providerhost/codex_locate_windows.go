//go:build windows

package providerhost

// The Windows half of the fixed location list in
// contracts/catalog/provider-native-enrollment.v1.md: each PATH entry, the npm
// wrapper directory, %LOCALAPPDATA%/Programs, the scoop and chocolatey shim
// directories, and %USERPROFILE%/.codex. No surface names, accepts or displays
// an entry of this list: it is host-owned and fixed.

import (
	"os"
	"path/filepath"
	"strings"
)

// codexSearchDirectories is the list, in search order. PATH comes first because
// an operator who installed Codex deliberately usually put it there.
func codexSearchDirectories() []string {
	seen := make(map[string]struct{}, codexSearchDirectoryLimit)
	out := make([]string, 0, codexSearchDirectoryLimit)
	out = pathListDirectories(out, seen)
	appData := os.Getenv("APPDATA")
	localAppData := os.Getenv("LOCALAPPDATA")
	userProfile := os.Getenv("USERPROFILE")
	programData := os.Getenv("ProgramData")
	// The Codex app's own install (measured 2026-09-04, gormlin:663): a
	// content-addressed directory under OpenAI\Codex\bin whose name changes
	// with every update. Walk that bin directory's immediate children, bounded.
	codexAppBin := join(localAppData, "OpenAI", "Codex", "bin")
	out = appendSearchDirectory(out, seen, codexAppBin)
	out = appendChildDirectories(out, seen, codexAppBin)
	// The official standalone installer writes its user-level executable here.
	out = appendSearchDirectory(out, seen, join(localAppData, "Programs", "OpenAI", "Codex", "bin"))
	for _, entry := range []string{
		join(appData, "npm"),
		join(localAppData, "Programs"),
		join(localAppData, "Programs", "codex"),
		join(localAppData, "Programs", "codex", "bin"),
		join(userProfile, ".codex"),
		join(userProfile, ".codex", "bin"),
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

// join returns "" for an unset root so an absent environment variable never
// produces a relative or bogus candidate directory.
func join(root string, parts ...string) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

// codexExecutableNames are the file names this host recognizes as Codex in a
// searched directory. The real executable is preferred over a wrapper by order.
func codexExecutableNames() []string {
	return []string{"codex.exe", "codex.cmd", "codex.bat", "codex.ps1", "codex.js"}
}

// resolveCodexCandidate turns one found candidate into the path to pin, plus the
// reason for the candidate log. A .cmd, .bat or .ps1 wrapper is never the pinned
// value: the Node script or real executable behind it is.
func resolveCodexCandidate(path string) (string, codexResolution) {
	if !regularFile(path) {
		return "", codexUnresolvedFile
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat", ".ps1":
		for _, target := range wrapperTargets(path) {
			if resolved, ok := finalCodexTarget(target); ok {
				return resolved, codexResolvedWrapper
			}
		}
		return "", codexUnresolvedWrapper
	case ".exe":
		return path, codexResolvedExecutable
	case ".js", ".cjs", ".mjs":
		return preferNativeSibling(path), codexResolvedExecutable
	}
	return "", codexUnresolvedExtension
}

// nativeSibling reports whether this sibling of a resolved Node script is the
// platform binary of the same package, which is what the launcher can run.
func nativeSibling(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".exe") && regularFile(path)
}

// searchDirectoryKey folds case because the Windows filesystem does.
func searchDirectoryKey(path string) string { return strings.ToLower(path) }

// samePath compares two already cleaned absolute paths the way this filesystem
// does, so a case difference is not read as a different executable.
func samePath(left, right string) bool {
	return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
}
