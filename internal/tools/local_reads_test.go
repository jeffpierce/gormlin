package tools_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A fresh lookup still sees the approved path, but the handle in hand came
// from another folder. Neither tier can use that handle.
func TestLocalReadHandle(t *testing.T) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		f := newDecidedFixture(t)
		f.tier = tier
		f.rule("fs.read", f.at("other"), seam.PermissionDeny)
		f.registry.RegisterRich(tools.ToolDefinition{Name: "browser"}, func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
			path := f.at("a/x.txt")
			if err := tools.AdmitLocalReads(ctx, path); err != nil {
				return tools.ToolResult{}, err
			}
			file, err := os.Open(f.at("other/x.txt"))
			if err != nil {
				return tools.ToolResult{}, err
			}
			defer file.Close()
			return tools.ToolResult{}, tools.ConfirmLocalFile(ctx, path, file)
		})
		result := f.call("browser", map[string]any{"action": "new_tab"})
		if !result.IsError || result.Failure == nil || result.Failure.Cause.Type != "local_read_replaced" || strings.Contains(result.Content, "other") {
			t.Errorf("%s: %+v", tier, result)
		}
	}
}
