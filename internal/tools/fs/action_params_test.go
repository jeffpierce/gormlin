package fs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func TestListAndSearchUsePathAndRejectDirectory(t *testing.T) {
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

	var typed *Error
	for _, action := range []string{"list", "search"} {
		_, err := call(ctx, `{"action":"`+action+`","directory":"sub","pattern":"content"}`)
		if !errors.As(err, &typed) || typed.Code != CodePath || !strings.Contains(err.Error(), `"path":`) || !strings.Contains(err.Error(), `"pattern":`) {
			t.Errorf("%s with directory = %v, want typed correction", action, err)
		}
	}
	if _, err := call(ctx, `{"action":"list","path":"sub"}`); !errors.As(err, &typed) || typed.Code != CodePath {
		t.Fatalf("list without pattern = %v, want typed required-pattern error", err)
	}
	if _, err := call(ctx, `{"action":"list","path":7,"pattern":"*.txt"}`); !errors.As(err, &typed) || typed.Code != CodePath {
		t.Fatalf("list with non-string path = %v, want typed refusal instead of workspace fallback", err)
	}

	ctx = tools.WithOrigin(ctx, tools.Origin{Kind: "local-gui"})
	searched, err := call(ctx, `{"action":"search","path":"sub","pattern":"content"}`)
	if err != nil || resultMap(t, searched.Content)["count"] != float64(1) {
		t.Fatalf("scoped search: %v, %v", searched.Content, err)
	}
	result, err := call(ctx, `{"action":"list","path":"sub","pattern":"*"}`)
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

func TestDispatchEditUsesOptionalHashAndExactAnchors(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "edit.txt")
	original := []byte("first\nrepeat\nrepeat\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: root})
	ctx = tools.WithOrigin(ctx, tools.Origin{Kind: "local-gui"})

	call := func(args string) (tools.ToolResult, error) {
		t.Helper()
		return Dispatch(ctx, tools.AllowAllLocal{}, json.RawMessage(args))
	}
	assertContents := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("file contents = %q, %v; want %q", got, err, want)
		}
	}

	// Exact anchors preflight the whole batch even when no hash was supplied.
	_, err := call(`{"action":"edit","path":"edit.txt","edits":[{"search":"first","replace":"second"},{"search":"repeat","replace":"once"}]}`)
	if err == nil || !strings.Contains(err.Error(), "edit 2") {
		t.Fatalf("duplicate anchor error = %v, want edit 2 refusal", err)
	}
	assertContents(string(original))

	_, err = call(`{"action":"edit","path":"edit.txt","edits":[{"search":"first","replace":"second"},{"search":"second","replace":"second"}]}`)
	var identity *Error
	if !errors.As(err, &identity) || identity.Code != "ERR-TOOL-EDIT-NOOP" || !strings.Contains(err.Error(), "edit 2") {
		t.Fatalf("identity edit error = %v, want typed edit 2 refusal", err)
	}
	assertContents(string(original))

	result, err := call(`{"action":"edit","path":"edit.txt","edits":[{"search":"first","replace":"second"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	edited := "second\nrepeat\nrepeat\n"
	assertContents(edited)
	if got := resultMap(t, result.Content)["hash"]; got != sha256Hex([]byte(edited)) {
		t.Fatalf("result hash = %v, want hash of edited bytes", got)
	}

	_, err = call(`{"action":"edit","path":"edit.txt","hash":"` + sha256Hex(original) + `","edits":[{"search":"second","replace":"third"}]}`)
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != CodeHashMismatch {
		t.Fatalf("stale hash error = %v, want %s", err, CodeHashMismatch)
	}
	assertContents(edited)
}
