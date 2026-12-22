package browser

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The local page a navigation opens is the one the call was decided about. A
// page saved again since opens; one from another folder of the project, put
// under the same address, does not. Pages it leads to are checked as before.
func TestProjectNavigationOpensOnlyTheDecidedPage(t *testing.T) {
	for _, change := range []string{"none", "saved", "swapped"} {
		fx := newFileTabFixture(t)
		sub, other := filepath.Join(fx.project, "sub"), filepath.Join(fx.project, "other")
		page := filepath.Join(sub, "page.html")
		for path, body := range map[string]string{page: "decided", filepath.Join(other, "page.html"): "other", filepath.Join(fx.project, "next.html"): "next"} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var gate func(string, bool) (*localfile.Opened, error)
		f := &Family{GuardFileNavigation: func(_ context.Context, next func(string, bool) (*localfile.Opened, error)) { gate = next }}
		registry := tools.NewRegistry(tools.TierPolicy{})
		registry.RegisterRich(tools.ToolDefinition{Name: "browser"}, func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
			f.guardFileNavigation(ctx, "navigate")
			return tools.TextResult("guarded"), nil
		})
		raw, _ := json.Marshal(map[string]any{"action": "navigate", "url": fileTabURL(page)})
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1", WorkspaceRoot: fx.project,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}})
		if result, err := registry.Run(ctx, tools.ToolCall{ID: "c", Name: "browser", Arguments: raw}); err != nil || result.IsError {
			t.Fatal(result, err)
		}
		var err error
		switch change {
		case "saved":
			if err = os.WriteFile(page+".tmp", []byte("decided, saved again"), 0o600); err == nil {
				err = os.Rename(page+".tmp", page)
			}
		case "swapped": // renamed, which needs no link
			if err = os.Rename(sub, sub+"-aside"); err == nil {
				err = os.Rename(other, sub)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		opened, err := gate(fileTabURL(page), false)
		if change == "swapped" {
			if opened != nil || err == nil || !strings.Contains(err.Error(), "replaced") || !strings.Contains(err.Error(), "Try again") {
				t.Errorf("the swapped page: %+v %v", opened, err)
			}
		} else if err != nil {
			t.Errorf("%s: %v", change, err)
		} else {
			body, _ := io.ReadAll(opened.File)
			opened.File.Close()
			if !strings.HasPrefix(string(body), "decided") {
				t.Errorf("%s: opened %q", change, body)
			}
		}
		next, err := gate(fileTabURL(filepath.Join(fx.project, "next.html")), false)
		if err != nil {
			t.Fatalf("%s: a page it leads to: %v", change, err)
		}
		next.File.Close()
	}
}
