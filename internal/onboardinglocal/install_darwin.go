//go:build darwin

package onboardinglocal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type darwinInstaller struct{}

func newPlatformInstaller() platformInstaller { return darwinInstaller{} }

func (darwinInstaller) observe(ctx context.Context, m *Manager, op *operation) installObservation {
	obs := installObservation{platform: "darwin", state: "missing", minimumOS: "14.0", available: true,
		effects: []string{"Download the official Ollama disk image.", "Copy Ollama.app into your user Applications folder if it is absent.", "Open Ollama.app; macOS may ask to add its command-line tool."}}
	osVersion, err := darwinOSVersion(ctx, m, op)
	if err != nil {
		obs.cause = "os_version_unavailable"
		return obs
	}
	for _, path := range darwinAppPaths() {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			executable, err := darwinBundleExecutable(ctx, m, op, path)
			if err == nil && executable != "" && filepath.Base(executable) == executable {
				if _, err := os.Stat(filepath.Join(path, "Contents", "MacOS", executable)); err == nil {
					obs.state, obs.appPath = "installed", path
					if minimum, err := darwinMinimumOS(ctx, m, op, path); err == nil {
						obs.minimumOS = minimum
					} else {
						obs.cause = "minimum_os_unavailable"
					}
				} else {
					obs.state, obs.available, obs.cause = "incomplete", false, "install_incomplete"
				}
			} else {
				obs.state, obs.available, obs.cause = "incomplete", false, "install_incomplete"
			}
			break
		}
	}
	if !versionAtLeast(osVersion, obs.minimumOS) {
		obs.available, obs.cause = false, "unsupported_os_version"
	}
	return obs
}

func (darwinInstaller) install(ctx context.Context, m *Manager, op *operation) error {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return &Error{Cause: "install_path_unavailable"}
	}
	staging, err := os.MkdirTemp("", "gormlin-ollama-*")
	if err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	defer os.RemoveAll(staging)
	dmg := filepath.Join(staging, "Ollama.dmg")
	if err := downloadFile(ctx, m.downloadClient, "https://ollama.com/download/Ollama.dmg", dmg); err != nil {
		return err
	}
	mount := filepath.Join(staging, "mount")
	if err := os.Mkdir(mount, 0700); err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	if _, err := runOwnedCommand(ctx, m, op, "/usr/bin/hdiutil", "attach", "-readonly", "-nobrowse", "-mountpoint", mount, dmg); err != nil {
		return &Error{Cause: "installer_mount_failed"}
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_, _ = runOwnedCommand(cleanup, m, nil, "/usr/bin/hdiutil", "detach", mount)
	}()
	source := filepath.Join(mount, "Ollama.app")
	if _, err := os.Stat(source); err != nil {
		return &Error{Cause: "installer_contents_unavailable"}
	}
	if _, err := runOwnedCommand(ctx, m, op, "/usr/bin/codesign", "--verify", "--deep", "--strict", source); err != nil {
		return &Error{Cause: "installer_signature_invalid"}
	}
	osVersion, err := darwinOSVersion(ctx, m, op)
	if err != nil {
		return &Error{Cause: "os_version_unavailable"}
	}
	minimum, err := darwinMinimumOS(ctx, m, op, source)
	if err != nil {
		return &Error{Cause: "minimum_os_unavailable"}
	}
	if !versionAtLeast(osVersion, minimum) {
		return &Error{Cause: "unsupported_os_version"}
	}
	applications := filepath.Join(home, "Applications")
	if err := os.MkdirAll(applications, 0755); err != nil {
		return &Error{Cause: "install_path_unavailable"}
	}
	target := filepath.Join(applications, "Ollama.app")
	if _, err := os.Lstat(target); err == nil {
		return &Error{Cause: "install_target_exists"}
	} else if !errors.Is(err, os.ErrNotExist) {
		return &Error{Cause: "install_path_unavailable"}
	}
	copyPath := filepath.Join(applications, ".Ollama.app-install-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".app")
	defer os.RemoveAll(copyPath)
	if _, err := runOwnedCommand(ctx, m, op, "/usr/bin/ditto", source, copyPath); err != nil {
		return &Error{Cause: "install_copy_failed"}
	}
	if _, err := runOwnedCommand(ctx, m, op, "/usr/bin/codesign", "--verify", "--deep", "--strict", copyPath); err != nil {
		return &Error{Cause: "installer_signature_invalid"}
	}
	if err := unix.RenameatxNp(unix.AT_FDCWD, copyPath, unix.AT_FDCWD, target, unix.RENAME_EXCL); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return &Error{Cause: "install_target_exists"}
		}
		return &Error{Cause: "install_publish_failed"}
	}
	return nil
}

func darwinOSVersion(ctx context.Context, m *Manager, op *operation) (string, error) {
	output, err := runOwnedCommand(ctx, m, op, "/usr/bin/sw_vers", "-productVersion")
	return strings.TrimSpace(string(output)), err
}

func darwinMinimumOS(ctx context.Context, m *Manager, op *operation, appPath string) (string, error) {
	plist := filepath.Join(appPath, "Contents", "Info.plist")
	output, err := runOwnedCommand(ctx, m, op, "/usr/bin/plutil", "-extract", "LSMinimumSystemVersion", "raw", "-o", "-", plist)
	return strings.TrimSpace(string(output)), err
}

func darwinBundleExecutable(ctx context.Context, m *Manager, op *operation, appPath string) (string, error) {
	plist := filepath.Join(appPath, "Contents", "Info.plist")
	output, err := runOwnedCommand(ctx, m, op, "/usr/bin/plutil", "-extract", "CFBundleExecutable", "raw", "-o", "-", plist)
	return strings.TrimSpace(string(output)), err
}

func (darwinInstaller) start(ctx context.Context, m *Manager, op *operation, appPath string) error {
	if !filepath.IsAbs(appPath) || !strings.HasSuffix(appPath, ".app") {
		return &Error{Cause: "install_launch_failed"}
	}
	if _, err := runOwnedCommand(ctx, m, op, "/usr/bin/open", "-a", appPath); err != nil {
		return &Error{Cause: "install_launch_failed"}
	}
	return nil
}

func darwinAppPaths() []string {
	home, _ := os.UserHomeDir()
	return []string{filepath.Join(home, "Applications", "Ollama.app"), "/Applications/Ollama.app"}
}

func versionAtLeast(actual, minimum string) bool {
	parse := func(value string) []int {
		parts := strings.Split(strings.TrimSpace(value), ".")
		result := make([]int, len(parts))
		for index, part := range parts {
			value, err := strconv.Atoi(part)
			if err != nil {
				return nil
			}
			result[index] = value
		}
		return result
	}
	left, right := parse(actual), parse(minimum)
	if left == nil || right == nil {
		return false
	}
	for index := 0; index < len(left) || index < len(right); index++ {
		var a, b int
		if index < len(left) {
			a = left[index]
		}
		if index < len(right) {
			b = right[index]
		}
		if a != b {
			return a > b
		}
	}
	return true
}
