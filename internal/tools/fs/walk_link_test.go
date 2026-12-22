package fs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// A link met in a walk is judged and read as the link in the open folder. The
// folder's name leads by then to another folder of the project, whose entries
// of the same names are a plain file and a link out.
func TestWalkReadsTheLinkInTheOpenFolder(t *testing.T) {
	for _, action := range []string{"search", "list"} {
		t.Run(action, func(t *testing.T) {
			f, ctx := newWalkFixture(t)
			sub, other := filepath.Join(f.project, "sub"), filepath.Join(f.project, "deep", "other")
			for path, body := range map[string]string{
				filepath.Join(f.project, "target.txt"): "needle TARGET\n",
				filepath.Join(other, "out.txt"):        "needle SWAPPED IN\n",
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for link, target := range map[string]string{
				filepath.Join(sub, "out.txt"):  filepath.Join(f.outside, "outside.txt"),
				filepath.Join(sub, "in.txt"):   filepath.Join("..", "target.txt"),
				filepath.Join(other, "in.txt"): filepath.Join(f.outside, "outside.txt"),
			} {
				if err := os.Symlink(target, link); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			testHookBeforeEnumerate = func(path string) {
				if path == sub {
					testHookBeforeEnumerate = nil
					swapForLinkOut(t, sub, other)
				}
			}
			t.Cleanup(func() { testHookBeforeEnumerate = nil })
			var result tools.ToolResult
			var err error
			if action == "search" {
				result, err = Search(ctx, map[string]any{"pattern": "needle", "directory": sub})
			} else {
				result, err = List(ctx, map[string]any{"pattern": "*", "directory": sub})
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(result.Content, "SWAPPED IN") || strings.Contains(result.Content, "OUTSIDE") || strings.Contains(result.Content, "out.txt") {
				t.Errorf("%s judged another entry than the one it read: %s", action, result.Content)
			}
			if !strings.Contains(result.Content, "in.txt") || action == "search" && !strings.Contains(result.Content, "needle TARGET") {
				t.Errorf("%s left out a link that leads inside: %s", action, result.Content)
			}
			if !strings.Contains(result.Content, `"denied":1`) {
				t.Errorf("%s did not count the link that leads out: %s", action, result.Content)
			}
		})
	}
}
