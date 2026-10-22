//go:build linux

package onboardinglocal

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

type linuxInstaller struct{}

func newPlatformInstaller() platformInstaller { return linuxInstaller{} }

func (linuxInstaller) observe(context.Context, *Manager, *operation) installObservation {
	path, err := exec.LookPath("ollama")
	if err != nil {
		path = linuxUserOllamaPath()
	}
	effects := []string{"Download the official Ollama Linux archive for this CPU architecture.", "Install only under your user account; no system directories, administrator privileges, or background services are used.", "Start Ollama for this user and pull the configured embedding model."}
	if path != "" {
		return installObservation{platform: "linux", state: "installed", appPath: path, available: true, effects: effects}
	}
	if _, ok := linuxArchiveName(runtime.GOARCH); !ok {
		return installObservation{platform: "linux", state: "unsupported", cause: "unsupported_architecture"}
	}
	return installObservation{platform: "linux", state: "missing", available: true, effects: effects}
}

func (linuxInstaller) install(ctx context.Context, m *Manager, op *operation) error {
	archiveName, ok := linuxArchiveName(runtime.GOARCH)
	if !ok {
		return &Error{Cause: "unsupported_architecture"}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return &Error{Cause: "install_path_unavailable"}
	}
	parent := filepath.Join(home, ".local", "opt")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return &Error{Cause: "install_path_unavailable"}
	}
	target := filepath.Join(parent, "gormlin-ollama")
	if _, err := os.Lstat(target); err == nil {
		return &Error{Cause: "install_target_exists"}
	} else if !errors.Is(err, os.ErrNotExist) {
		return &Error{Cause: "install_path_unavailable"}
	}
	work, err := os.MkdirTemp("", "gormlin-ollama-download-*")
	if err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	defer os.RemoveAll(work)
	archive := filepath.Join(work, archiveName)
	url := "https://ollama.com/download/" + archiveName
	if err := downloadFile(ctx, m.downloadClient, url, archive); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".gormlin-ollama-install-*")
	if err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	defer os.RemoveAll(stage)
	if err := extractLinuxOllamaArchive(ctx, archive, stage); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(stage, "bin", "ollama")); err != nil {
		return &Error{Cause: "installer_contents_unavailable"}
	}
	if _, err := os.Stat(filepath.Join(stage, "lib", "ollama")); err != nil {
		return &Error{Cause: "installer_contents_unavailable"}
	}
	if err := unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, target, unix.RENAME_NOREPLACE); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return &Error{Cause: "install_target_exists"}
		}
		return &Error{Cause: "install_publish_failed"}
	}
	return nil
}

func (linuxInstaller) start(ctx context.Context, m *Manager, op *operation, executable string) error {
	if !filepath.IsAbs(executable) || filepath.Base(executable) != "ollama" {
		return &Error{Cause: "install_launch_failed"}
	}
	var env []string
	if home, err := os.UserHomeDir(); err == nil {
		userInstall := filepath.Join(home, ".local", "opt", "gormlin-ollama", "bin", "ollama")
		libraryPath := ""
		if executable == userInstall {
			libraryPath = filepath.Join(home, ".local", "opt", "gormlin-ollama", "lib", "ollama")
		} else if executable == filepath.Join(home, ".local", "bin", "ollama") {
			candidate := filepath.Join(home, ".local", "lib", "ollama")
			if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
				libraryPath = candidate
			}
		}
		if libraryPath != "" {
			env = os.Environ()
			prefix := "OLLAMA_LIBRARY_PATH="
			found := false
			for index, value := range env {
				if strings.HasPrefix(value, prefix) {
					env[index], found = prefix+libraryPath, true
				}
			}
			if !found {
				env = append(env, prefix+libraryPath)
			}
		}
	}
	if err := startOwnedCommandWithEnv(ctx, m, op, executable, env, "serve"); err != nil {
		return &Error{Cause: "install_launch_failed"}
	}
	return nil
}

func linuxArchiveName(goarch string) (string, bool) {
	switch goarch {
	case "amd64":
		return "ollama-linux-amd64.tar.zst", true
	case "arm64":
		return "ollama-linux-arm64.tar.zst", true
	default:
		return "", false
	}
}

func linuxUserOllamaPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	for _, path := range []string{filepath.Join(home, ".local", "opt", "gormlin-ollama", "bin", "ollama"), filepath.Join(home, ".local", "bin", "ollama")} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return path
		}
	}
	return ""
}
