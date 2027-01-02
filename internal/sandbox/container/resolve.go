package container

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// runtimePath resolves one supported container runtime CLI (docker or podman)
// to an absolute executable path. PATH is searched first; relative hits
// (including exec.ErrDot) are rejected because a runtime must never resolve
// against the process working directory. When PATH has no match, a finite
// list of canonical absolute install locations for the host OS is tried with
// exec.LookPath; there is no shell and no disk scan.
func runtimePath(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name != "docker" && name != "podman" {
		err := fmt.Errorf("unsupported container runtime %q: only docker and podman are supported", name)
		slog.Default().Debug("sandbox.container.resolve", "module", "sandbox.container",
			"runtime", name, "cause", err.Error())
		return "", err
	}
	if found, err := lookPathAbsolute(name); err == nil {
		slog.Default().Debug("sandbox.container.resolve", "module", "sandbox.container",
			"runtime", name, "path", found, "source", "path")
		return found, nil
	}
	checked := canonicalRuntimePaths(name)
	for _, candidate := range checked {
		if found, ok := lookAbsolute(candidate); ok {
			slog.Default().Debug("sandbox.container.resolve", "module", "sandbox.container",
				"runtime", name, "path", found, "source", "standard-location")
			return found, nil
		}
	}
	hint := "install Podman, or add its directory to PATH"
	if name == "docker" {
		hint = "install Docker Desktop or the docker CLI, or add its directory to PATH"
	}
	cause := fmt.Sprintf("%s not found: not on PATH (relative PATH entries are ignored) and not in %s; %s",
		name, strings.Join(checked, ", "), hint)
	err := errors.New(cause)
	slog.Default().Debug("sandbox.container.resolve", "module", "sandbox.container",
		"runtime", name, "cause", cause)
	return "", err
}

// lookPathAbsolute searches PATH and rejects anything that is not an absolute
// path, including the exec.ErrDot case for a relative PATH entry.
func lookPathAbsolute(name string) (string, error) {
	found, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(found) {
		return "", fmt.Errorf("%w: %s resolved to relative path %q", exec.ErrDot, name, found)
	}
	return filepath.Clean(found), nil
}

// lookAbsolute checks one canonical candidate path. Non-absolute candidates
// are skipped: an unset or relative environment root must never resolve
// against the working directory.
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
