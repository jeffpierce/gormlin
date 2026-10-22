package fs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/workspace"
)

func TestWriteNoOverwritePreservesExistingFile(t *testing.T) {
	root := t.TempDir()
	ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: root})
	path := filepath.Join(root, "sentinel.txt")
	before := []byte("keep this original content\n")
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	beforeHash := sha256Hex(before)

	_, err := Write(ctx, map[string]interface{}{
		"path": "sentinel.txt", "content": "should not land", "overwrite": false,
	})
	var toolErr *Error
	if !errors.As(err, &toolErr) || toolErr.Code != CodePath || !errors.Is(err, os.ErrExist) || !strings.Contains(err.Error(), "overwrite:false") {
		t.Fatalf("existing-file refusal = %v, want typed, actionable exists error", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) || sha256Hex(after) != beforeHash {
		t.Fatalf("overwrite:false changed existing file: bytes=%q hash=%s", after, sha256Hex(after))
	}

	// A new target is allowed, while omitting the flag retains the established
	// replacement behavior. These controls distinguish a guard from a disabled
	// write path.
	if _, err := Write(ctx, map[string]interface{}{
		"path": "new.txt", "content": "created", "overwrite": false,
	}); err != nil {
		t.Fatalf("create with overwrite:false: %v", err)
	}
	created, err := os.ReadFile(filepath.Join(root, "new.txt"))
	if err != nil || string(created) != "created" {
		t.Fatalf("new file = %q, %v", created, err)
	}
	if _, err := Write(ctx, map[string]interface{}{
		"path": "sentinel.txt", "content": "deliberate replacement",
	}); err != nil {
		t.Fatalf("default replacement: %v", err)
	}
	replaced, err := os.ReadFile(path)
	if err != nil || string(replaced) != "deliberate replacement" {
		t.Fatalf("default replacement = %q, %v", replaced, err)
	}
}

func TestWriteRejectsConflictingModes(t *testing.T) {
	ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: t.TempDir()})
	for _, tc := range []struct {
		name   string
		params map[string]interface{}
	}{
		{"append and overwrite", map[string]interface{}{"path": "x", "append": true, "overwrite": false}},
		{"append and hash", map[string]interface{}{"path": "x", "append": true, "hash": "abc"}},
		{"hash and no overwrite", map[string]interface{}{"path": "x", "hash": "abc", "overwrite": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Write(ctx, tc.params)
			var toolErr *Error
			if !errors.As(err, &toolErr) || toolErr.Code != CodePath {
				t.Fatalf("conflicting mode = %v, want typed path error", err)
			}
		})
	}
}
