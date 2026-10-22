//go:build !windows && !darwin

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func cefReleaseDir() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("cef gate: resolve executable: %w", err)
	}
	releaseDir := filepath.Join(filepath.Dir(executable), "cef")
	if override := os.Getenv(cefReleaseDirEnv); override != "" {
		releaseDir = override
	}
	return releaseDir, nil
}

func cefLibraryPath(releaseDir string) string {
	return filepath.Join(releaseDir, "libcef.so")
}
