package container

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// runtimePath resolves one supported container runtime CLI (docker or podman)
// to an absolute executable path.
//
// PATH is walked entry by entry in its own order and only absolute entries are
// consulted: a relative entry (including the empty entry, which means the
// working directory) would resolve against the process working directory, so it
// is skipped instead of being turned into a hit. Because the walk continues past
// a relative entry, an earlier relative entry can never mask a later absolute
// install of the runtime. Each absolute entry is joined with name and probed by
// lookAbsolute, which lets exec.LookPath apply the platform's executable-suffix
// rules (PATHEXT on Windows). When PATH yields nothing, a finite list of
// canonical absolute install locations for the host OS is tried; there is no
// shell and no disk scan.
func runtimePath(name string) (string, error) {
	if name != "docker" && name != "podman" {
		return "", fmt.Errorf("unsupported container runtime %q: only docker and podman are supported", name)
	}
	found, absolute, relative := searchPath(name)
	if found != "" {
		return found, nil
	}
	checked := canonicalRuntimePaths(name)
	for _, candidate := range checked {
		if found, ok := lookAbsolute(candidate); ok {
			return found, nil
		}
	}
	hint := "install Podman, or add its directory to PATH"
	if name == "docker" {
		hint = "install Docker Desktop or the docker CLI, or add its directory to PATH"
	}
	// The message is the operator-visible cause: Refresh logs it verbatim as
	// sandbox.container.unavailable's cause, so it names the entries that were
	// ignored and every fixed location that was tried.
	return "", fmt.Errorf("%s not found: searched %d absolute PATH entries (%d relative PATH entries ignored: a runtime never resolves against the working directory), not in %s; %s",
		name, absolute, relative, strings.Join(checked, ", "), hint)
}

// searchPath walks PATH in order and returns the first absolute executable for
// name, plus how many absolute entries were searched and how many relative ones
// were skipped. A relative entry is never probed, so it cannot claim the hit.
func searchPath(name string) (found string, absolute, relative int) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			// Includes "" (the working directory) and any relative directory.
			relative++
			continue
		}
		absolute++
		if path, ok := lookAbsolute(filepath.Join(dir, name)); ok {
			return path, absolute, relative
		}
	}
	return "", absolute, relative
}

// lookAbsolute checks one absolute candidate path. Non-absolute candidates are
// skipped: an unset or relative environment root must never resolve against the
// working directory.
func lookAbsolute(candidate string) (string, bool) {
	if !filepath.IsAbs(candidate) {
		return "", false
	}
	found, err := exec.LookPath(candidate)
	if err != nil || !filepath.IsAbs(found) {
		return "", false
	}
	return filepath.Clean(found), true
}

// canonicalRuntimePaths lists the fixed CLI locations for name on the current
// OS. Paths under environment roots (ProgramFiles, LOCALAPPDATA, HOME) are
// dropped when that root is empty or relative.
func canonicalRuntimePaths(name string) []string {
	bin := name
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		programFiles := os.Getenv("ProgramFiles")
		localAppData := os.Getenv("LOCALAPPDATA")
		if name == "docker" {
			dirs = append(dirs,
				filepath.Join(programFiles, "Docker", "Docker", "resources", "bin"),
				filepath.Join(localAppData, "Programs", "DockerDesktop", "resources", "bin"),
			)
		} else {
			dirs = append(dirs,
				filepath.Join(programFiles, "RedHat", "Podman"),
				filepath.Join(localAppData, "Programs", "Podman"),
			)
		}
	case "darwin":
		home, _ := os.UserHomeDir()
		if name == "docker" {
			dirs = append(dirs,
				"/Applications/Docker.app/Contents/Resources/bin",
				filepath.Join(home, ".docker", "bin"),
			)
		} else {
			dirs = append(dirs, "/opt/podman/bin")
		}
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	default:
		dirs = append(dirs, "/usr/local/bin", "/usr/bin", "/snap/bin")
	}
	paths := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		paths = append(paths, filepath.Join(filepath.Clean(dir), bin))
	}
	return paths
}
