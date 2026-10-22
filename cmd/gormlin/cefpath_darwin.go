//go:build darwin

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
	exeDir := filepath.Dir(executable)
	// Main: Gormlin.app/Contents/MacOS/gormlin -> Contents/Frameworks.
	releaseDir := filepath.Clean(filepath.Join(exeDir, "..", "Frameworks"))
	// Each CEF subprocess runs from its own typed helper bundle. All helpers
	// load the framework from the outer Gormlin.app/Contents/Frameworks.
	if isCEFHelperBundle(filepath.Base(filepath.Dir(filepath.Dir(exeDir)))) {
		releaseDir = filepath.Clean(filepath.Join(exeDir, "..", "..", ".."))
	}
	if override := os.Getenv(cefReleaseDirEnv); override != "" {
		releaseDir = override
	}
	return releaseDir, nil
}

func isCEFHelperBundle(name string) bool {
	switch name {
	case "Gormlin Helper.app", "Gormlin Helper (Alerts).app", "Gormlin Helper (GPU).app",
		"Gormlin Helper (Plugin).app", "Gormlin Helper (Renderer).app":
		return true
	default:
		return false
	}
}

func cefLibraryPath(releaseDir string) string {
	return filepath.Join(releaseDir, "Chromium Embedded Framework.framework", "Chromium Embedded Framework")
}
