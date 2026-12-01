package tools

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/toolperm"
)

func TestPermissionAuditLogsRawOutsideWorkspacePath(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	outsidePath := filepath.Join(outside, "private.txt")
	var output bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	req := toolperm.Request{Subjects: []string{"fs.read"}, Scopes: permissionScopes(
		Resource{Kind: "path", Primary: outsidePath}, []string{root},
	)}
	settlePermission(context.Background(), nil, ExecutionContext{}, ToolCall{ID: "call"}, req,
		toolperm.Verdict{Outcome: toolperm.Allow, Source: "default"})
	if !strings.Contains(output.String(), outsidePath) {
		t.Fatalf("permission log omitted raw outside-workspace scope %q: %s", outsidePath, output.String())
	}
}
