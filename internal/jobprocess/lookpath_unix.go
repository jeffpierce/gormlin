//go:build unix

package jobprocess

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func executablePath(specExecutable string, env []string, workdir string) (string, error) {
	if strings.ContainsRune(specExecutable, '/') {
		candidate := specExecutable
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(workdir, candidate)
		}
		if executableFile(candidate) {
			return filepath.Clean(candidate), nil
		}
		return "", errors.New("executable path is unavailable")
	}
	search := ""
	for _, entry := range env {
		if name, value, ok := strings.Cut(entry, "="); ok && name == "PATH" {
			search = value
		}
	}
	if env == nil {
		search = os.Getenv("PATH")
	}
	for _, dir := range filepath.SplitList(search) {
		if dir == "" {
			dir = workdir
		} else if !filepath.IsAbs(dir) {
			dir = filepath.Join(workdir, dir)
		}
		candidate := filepath.Join(dir, specExecutable)
		if executableFile(candidate) {
			return filepath.Clean(candidate), nil
		}
	}
	return "", errors.New("executable was not found in the process environment PATH")
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
