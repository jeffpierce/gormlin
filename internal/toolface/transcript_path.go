package toolface

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// TranscriptPathError is a refused transcript_path. Cause names the rule.
type TranscriptPathError struct{ Cause string }

func (e *TranscriptPathError) Error() string { return "transcript_path refused: " + e.Cause }

// DefaultTranscriptRoots are the Claude and Codex transcript roots: the
// per-user ~/.claude and ~/.codex directories, plus CLAUDE_CONFIG_DIR and
// CODEX_HOME when the operator set them.
func DefaultTranscriptRoots() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil, fmt.Errorf("transcript roots: user home directory is unavailable: %v", err)
	}
	roots := []string{filepath.Join(home, ".claude"), filepath.Join(home, ".codex")}
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			roots = append(roots, v)
		}
	}
	return roots, nil
}

// ValidateTranscriptPath returns the symlink-resolved absolute local path when
// raw lies under one of roots. It never touches the filesystem before the
// lexical UNC/device refusal, because opening or resolving a UNC path is what
// makes Windows authenticate to the remote host. A path that does not exist
// returns ("", os.ErrNotExist) so the caller can treat it as no transcript.
func ValidateTranscriptPath(raw string, roots []string) (string, error) {
	if err := refuseNonLocal(raw); err != nil {
		return "", err
	}
	if !filepath.IsAbs(raw) {
		return "", &TranscriptPathError{Cause: "path must be absolute"}
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(raw))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", os.ErrNotExist
		}
		return "", &TranscriptPathError{Cause: "cannot resolve path: " + err.Error()}
	}
	if err := refuseNonLocal(resolved); err != nil {
		return "", &TranscriptPathError{Cause: "resolved target is not local: " + err.Error()}
	}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		r, err := filepath.EvalSymlinks(filepath.Clean(root))
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(r, resolved)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return resolved, nil
		}
	}
	return "", &TranscriptPathError{Cause: "path is outside the Claude and Codex transcript roots"}
}

func refuseNonLocal(p string) error {
	if strings.ContainsRune(p, 0) {
		return &TranscriptPathError{Cause: "path contains a NUL byte"}
	}
	if runtime.GOOS == "windows" {
		n := strings.ReplaceAll(p, "/", `\`)
		if strings.HasPrefix(n, `\`) {
			return &TranscriptPathError{Cause: "UNC, device and drive-less rooted paths are refused"}
		}
		if len(n) < 3 || n[1] != ':' || n[2] != '\\' {
			return &TranscriptPathError{Cause: "path must start with a local drive letter"}
		}
	}
	return nil
}
