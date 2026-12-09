package fs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

type walkFixture struct{ project, outside string }

func newWalkFixture(t *testing.T) (walkFixture, context.Context) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	f := walkFixture{project: filepath.Join(base, "project"), outside: filepath.Join(base, "outside")}
	for path, body := range map[string]string{
		filepath.Join(f.project, "sub", "inside.txt"): "needle inside\n",
		filepath.Join(f.outside, "outside.txt"):       "needle OUTSIDE ONLY\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	boundary := tools.NewReadBoundary([]string{f.project}, nil, tools.CredentialSources{})
	return f, tools.WithReadBoundary(context.Background(), boundary)
}

// swapForLinkOut replaces folder with a link to target, keeping the original
// beside it under another name.
func swapForLinkOut(t *testing.T, folder, target string) {
	t.Helper()
	if err := os.Rename(folder, folder+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, folder); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// A folder is enumerated through the handle that was proven inside the
// boundary: swapped for a link out after it was opened, the walk still reads
// the folder it proved and never what the link now names.
func TestWalkEnumeratesTheProvenFolderNotItsName(t *testing.T) {
	for _, action := range []string{"search", "list"} {
		t.Run(action, func(t *testing.T) {
			f, ctx := newWalkFixture(t)
			sub := filepath.Join(f.project, "sub")
			testHookBeforeEnumerate = func(path string) {
				if path == sub {
					testHookBeforeEnumerate = nil
					swapForLinkOut(t, sub, f.outside)
				}
			}
			t.Cleanup(func() { testHookBeforeEnumerate = nil })
			var result tools.ToolResult
			var err error
			if action == "search" {
				result, err = Search(ctx, map[string]any{"pattern": "needle", "directory": f.project})
			} else {
				result, err = List(ctx, map[string]any{"pattern": "**/*", "directory": f.project})
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(result.Content, "OUTSIDE") || strings.Contains(result.Content, "outside.txt") || !strings.Contains(result.Content, "inside") {
				t.Fatalf("%s read through the swapped folder: %s", action, result.Content)
			}
		})
	}
}

// An entry swapped for a link out after its folder was opened is decided on
// what it is now, read through the folder's handle: refused, not read.
func TestWalkRefusesAnEntrySwappedAfterItsFolderWasOpened(t *testing.T) {
	f, ctx := newWalkFixture(t)
	sub := filepath.Join(f.project, "sub")
	testHookBeforeEnumerate = func(path string) {
		if path == f.project {
			testHookBeforeEnumerate = nil
			swapForLinkOut(t, sub, f.outside)
		}
	}
	t.Cleanup(func() { testHookBeforeEnumerate = nil })
	result, err := Search(ctx, map[string]any{"pattern": "needle", "directory": f.project})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Content, "OUTSIDE") || !strings.Contains(result.Content, "project mode did not read them") {
		t.Fatalf("search followed an entry swapped for a link out: %s", result.Content)
	}
}
