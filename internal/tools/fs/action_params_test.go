package fs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func TestListRejectsIgnoredPathAndUsesDirectory(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, "outside.txt"), filepath.Join(sub, "inside.txt")} {
		if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: root})
	call := func(ctx context.Context, args string) (tools.ToolResult, error) {
		return Dispatch(ctx, tools.AllowAllLocal{}, json.RawMessage(args))
	}

	// Even with a valid pattern, path must not be silently ignored. This
	// refusal precedes policy, so the absent origin cannot mask the bad input.
	_, err := call(ctx, `{"action":"list","path":"sub","pattern":"*.txt"}`)
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != CodePath {
		t.Fatalf("list with ignored path = %v, want typed parameter refusal", err)
	}
	if _, err := call(ctx, `{"action":"list","directory":"sub"}`); !errors.As(err, &typed) || typed.Code != CodePath {
		t.Fatalf("list without pattern = %v, want typed required-pattern error", err)
	}
	if _, err := call(ctx, `{"action":"list","directory":7,"pattern":"*.txt"}`); !errors.As(err, &typed) || typed.Code != CodePath {
		t.Fatalf("list with non-string directory = %v, want typed refusal instead of workspace fallback", err)
	}

	ctx = tools.WithOrigin(ctx, tools.Origin{Kind: "local-gui"})
	result, err := call(ctx, `{"action":"list","directory":"sub","pattern":"*.txt"}`)
	if err != nil {
		t.Fatalf("valid list: %v", err)
	}
	decoded := resultMap(t, result.Content)
	if decoded["count"] != float64(1) {
		t.Fatalf("valid scoped list count = %v, want 1", decoded["count"])
	}
	files, ok := decoded["files"].([]interface{})
	if !ok || len(files) != 1 || files[0].(map[string]interface{})["path"] != filepath.Join(sub, "inside.txt") {
		t.Fatalf("valid scoped list files = %v", decoded["files"])
	}
}
