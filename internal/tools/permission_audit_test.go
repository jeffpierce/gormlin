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
	// The scope is logged as the canonical path. On a machine whose TEMP is an
	// 8.3 short name (GitHub's Windows runners: C:\Users\RUNNER~1\...) that is
	// the long form (C:\Users\runneradmin\...), the same folder spelled
	// differently. Either spelling proves the path was logged unredacted.
	wants := []string{outsidePath}
	if resolved, err := filepath.EvalSymlinks(outside); err == nil {
		wants = append(wants, filepath.Join(resolved, "private.txt"))
	}
	logged := strings.ToLower(output.String())
	found := false
	for _, want := range wants {
		if strings.Contains(logged, strings.ToLower(want)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("permission log omitted raw outside-workspace scope %q: %s", wants, output.String())
	}
}
