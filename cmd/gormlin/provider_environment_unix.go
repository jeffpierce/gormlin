//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Managed Codex on macOS and Linux receives the host environment here, then
// managedprocess.New applies the explicit allowlist and records dropped names
// without values. The normalized PATH adds the existing common CLI locations,
// because an app started from Finder or a desktop launcher has a short PATH.
func providerHostEnvironment() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !existingDirectory(home) {
		return nil, fmt.Errorf("provider host: home directory unavailable")
	}
	tmp := os.TempDir()
	if !existingDirectory(tmp) {
		return nil, fmt.Errorf("provider host: temporary directory unavailable")
	}

	paths := []string{}
	seen := map[string]bool{}
	addPath := func(path string) {
		if !existingDirectory(path) {
			return
		}
		path = filepath.Clean(path)
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	for _, path := range filepath.SplitList(os.Getenv("PATH")) {
		addPath(path)
	}
	for _, path := range []string{
		filepath.Join(home, ".local", "bin"), filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".volta", "bin"),
		"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin",
	} {
		addPath(path)
	}
	if len(paths) == 0 {
		paths = []string{"/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"}
	}
	// Carry the host environment to managedprocess.New, where the allowlist is
	// applied and dropped variable names are recorded without their values.
	env := make([]string, 0, len(os.Environ())+3)
	for _, pair := range os.Environ() {
		key, _, ok := strings.Cut(pair, "=")
		if ok && (strings.EqualFold(key, "PATH") || strings.EqualFold(key, "HOME") || strings.EqualFold(key, "TMPDIR")) {
			continue
		}
		env = append(env, pair)
	}
	env = append(env, "HOME="+home, "PATH="+strings.Join(paths, string(os.PathListSeparator)), "TMPDIR="+tmp)
	return env, nil
}

func existingDirectory(path string) bool {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
