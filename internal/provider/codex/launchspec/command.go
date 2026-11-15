// Package launchspec preserves the selected Codex payload when it needs Node.
package launchspec

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Resolve returns an executable and argument prefix, never a shell command.
// The selected script remains the identity; the interpreter is an additional
// launch input. Standard npm wrappers prefer a sibling Node, then PATH.
func Resolve(selected string, env []string) (string, []string, error) {
	switch strings.ToLower(filepath.Ext(selected)) {
	case ".js", ".cjs", ".mjs":
	default:
		return selected, nil, nil
	}
	if !filepath.IsAbs(selected) {
		return "", nil, errors.New("codex script path is not absolute")
	}
	name := "node"
	if runtime.GOOS == "windows" {
		name = "node.exe"
	}
	dirs := []string{filepath.Dir(selected)}
	// npm's wrapper sits above node_modules, outside @openai/codex/bin.
	for dir := filepath.Dir(selected); ; dir = filepath.Dir(dir) {
		if filepath.Base(dir) == "node_modules" {
			dirs = append(dirs, filepath.Dir(dir))
			break
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	for _, pair := range env {
		key, value, ok := strings.Cut(pair, "=")
		if ok && strings.EqualFold(key, "PATH") {
			dirs = append(dirs, filepath.SplitList(value)...)
			break
		}
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0111 != 0) {
			return path, []string{filepath.Clean(selected)}, nil
		}
	}
	return "", nil, errors.New("codex script interpreter unavailable")
}

func Args(prefix []string, operation string) []string {
	return append(append([]string(nil), prefix...), operation)
}
