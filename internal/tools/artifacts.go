package tools

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

const artifactScheme = "gormlin-artifacts://"

// ErrArtifactExists identifies the no-overwrite outcome of Store.Put.
var ErrArtifactExists = errors.New("artifact already exists")

// ArtifactError preserves the operation and underlying filesystem cause for
// callers that need errors.Is/errors.As while keeping the message useful in a
// ToolResult.
type ArtifactError struct {
	Operation string
	Path      string
	Cause     error
}

func (e *ArtifactError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Path == "" {
		return fmt.Sprintf("artifact %s: %v", e.Operation, e.Cause)
	}
	return fmt.Sprintf("artifact %s %q: %v", e.Operation, e.Path, e.Cause)
}

func (e *ArtifactError) Unwrap() error { return e.Cause }

// Store writes tool payloads below Root/artifacts and exposes only a stable
// virtual-host URI to callers. Root is normally Gormlin's DataRoot.
type Store struct {
	Root string
}

// Put writes data once at Root/artifacts/<operationID>/<toolCallID>.<ext> and
// returns its absolute filesystem path plus the corresponding virtual-host
// URI. Directory creation is private to the store (0700); O_EXCL makes a
// repeated call fail rather than silently replacing an earlier result.
func (s Store) Put(operationID, toolCallID, ext string, data []byte) (string, string, error) {
	if s.Root == "" {
		return "", "", artifactError("resolve root", "", fmt.Errorf("root is empty"))
	}
	if err := validateArtifactPart("operation_id", operationID); err != nil {
		return "", "", artifactError("validate operation_id", "", err)
	}
	if err := validateArtifactPart("tool_call_id", toolCallID); err != nil {
		return "", "", artifactError("validate tool_call_id", "", err)
	}
	ext, err := normalizeExtension(ext)
	if err != nil {
		return "", "", artifactError("validate extension", "", err)
	}

	root, err := filepath.Abs(s.Root)
	if err != nil {
		return "", "", artifactError("resolve root", "", err)
	}
	artifactRoot := filepath.Join(root, "artifacts")
	if err := os.MkdirAll(artifactRoot, 0o700); err != nil {
		return "", "", artifactError("create directory", artifactRoot, err)
	}
	if err := os.Chmod(artifactRoot, 0o700); err != nil {
		return "", "", artifactError("protect directory", artifactRoot, err)
	}
	operationDir := filepath.Join(artifactRoot, operationID)
	if err := os.MkdirAll(operationDir, 0o700); err != nil {
		return "", "", artifactError("create directory", operationDir, err)
	}
	if err := os.Chmod(operationDir, 0o700); err != nil {
		return "", "", artifactError("protect directory", operationDir, err)
	}

	absolutePath := filepath.Join(operationDir, toolCallID+"."+ext)
	uri := artifactScheme + operationID + "/" + toolCallID + "." + ext
	file, err := os.OpenFile(absolutePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			err = ErrArtifactExists
		}
		return "", "", artifactError("put", absolutePath, err)
	}

	n, writeErr := file.Write(data)
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	closeErr := file.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		if removeErr := os.Remove(absolutePath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			slog.Warn("tool artifact cleanup failed", "module", "tools", "path", absolutePath, "err", removeErr)
		}
		return "", "", artifactError("write", absolutePath, writeErr)
	}

	slog.Info("tool artifact stored", "module", "tools", "operation_id", operationID,
		"tool_call_id", toolCallID, "uri", uri, "size", len(data))
	return absolutePath, uri, nil
}

func artifactError(operation, path string, cause error) error {
	return &ArtifactError{Operation: operation, Path: path, Cause: cause}
}

func validateArtifactPart(name, value string) error {
	if value == "" {
		return fmt.Errorf("%s is empty", name)
	}
	if value == "." || value == ".." || strings.ContainsAny(value, `/\\:*?"<>|`) {
		return fmt.Errorf("%s %q is not a single path component", name, value)
	}
	return nil
}

func normalizeExtension(ext string) (string, error) {
	ext = strings.TrimPrefix(ext, ".")
	if ext == "" || ext == "." || ext == ".." || strings.ContainsAny(ext, `/\\:*?"<>|`) {
		return "", fmt.Errorf("extension %q is not a simple file extension", ext)
	}
	return ext, nil
}
