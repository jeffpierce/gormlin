package procspawn

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// WorkerTempRoot selects the operator's optional scratch root for host-side
// worker processes. Confined workers get private children under this root.
func WorkerTempRoot() (string, error) {
	root := os.Getenv("GORMLIN_WORKER_TEMP")
	if root == "" {
		return "", nil
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("GORMLIN_WORKER_TEMP requires an absolute directory: %q", root)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", fmt.Errorf("prepare worker scratch: %w", err)
	}
	return root, nil
}

func WorkerTempEnv(env []string, dir string) []string {
	if dir == "" {
		return env
	}
	out := make([]string, 0, len(env)+4)
	for _, pair := range env {
		key, _, _ := strings.Cut(pair, "=")
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		switch key {
		case "GOTMPDIR", "TEMP", "TMP", "TMPDIR":
		default:
			out = append(out, pair)
		}
	}
	for _, key := range []string{"GOTMPDIR", "TEMP", "TMP", "TMPDIR"} {
		out = append(out, key+"="+dir)
	}
	return out
}
