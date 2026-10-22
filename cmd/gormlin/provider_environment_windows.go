//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func providerHostEnvironment() ([]string, error) {
	root := os.Getenv("SystemRoot")
	if root == "" || !filepath.IsAbs(root) {
		resolved, err := windows.GetWindowsDirectory()
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(resolved) {
			return nil, errors.New("provider host: Windows directory could not be synthesized")
		}
		root = resolved
	}
	paths := []string{filepath.Join(root, "System32")}
	seen := map[string]bool{strings.ToLower(filepath.Clean(paths[0])): true}
	for _, path := range filepath.SplitList(os.Getenv("PATH")) {
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		key := strings.ToLower(filepath.Clean(path))
		if !seen[key] {
			seen[key] = true
			paths = append(paths, path)
		}
	}
	// managedprocess.New applies the allowlist and logs names only. Carrying the
	// host environment here lets that same boundary report dropped credentials.
	env := make([]string, 0, len(os.Environ())+3)
	for _, pair := range os.Environ() {
		key, _, ok := strings.Cut(pair, "=")
		if ok && (strings.EqualFold(key, "SYSTEMROOT") || strings.EqualFold(key, "WINDIR") || strings.EqualFold(key, "PATH")) {
			continue
		}
		env = append(env, pair)
	}
	env = append(env, "SYSTEMROOT="+root, "WINDIR="+root, "PATH="+strings.Join(paths, string(os.PathListSeparator)))
	if !containsEnvName(env, "HOME") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			env = append(env, "HOME="+home)
		}
	}
	if !containsEnvName(env, "USERPROFILE") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			env = append(env, "USERPROFILE="+home)
		}
	}
	return env, nil
}

func containsEnvName(env []string, name string) bool {
	for _, pair := range env {
		key, _, ok := strings.Cut(pair, "=")
		if ok && strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}
