package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const preferredProfileFile = ".gormlin-default-profile"

func (flags cliFlags) dataRootSource() string {
	if flags.dataRootFromProfile {
		return "default-profile-selector"
	}
	if flags.dataRoot != "" {
		return "flag"
	}
	return "default"
}

// A host can select an existing operator profile for bare exe launches without
// changing that profile's versioned gormlin.json or moving its data.
func readPreferredProfileRoot(home string) (string, error) {
	path := filepath.Join(home, preferredProfileFile)
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read default profile selector: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return "", fmt.Errorf("default profile selector must be a small regular file: %s", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read default profile selector: %w", err)
	}
	root := strings.TrimSpace(string(raw))
	if root == "" || !filepath.IsAbs(root) {
		return "", fmt.Errorf("default profile selector must name an absolute directory: %s", path)
	}
	profile, err := os.Stat(root)
	if err != nil || !profile.IsDir() {
		return "", fmt.Errorf("selected Gormlin profile is unavailable: %s", root)
	}
	ledger := filepath.Join(root, "ledger", "gormlin-ledger.db")
	ledgerInfo, err := os.Stat(ledger)
	if err != nil || !ledgerInfo.Mode().IsRegular() {
		return "", fmt.Errorf("selected Gormlin profile has no ledger: %s", root)
	}
	return filepath.Clean(root), nil
}
