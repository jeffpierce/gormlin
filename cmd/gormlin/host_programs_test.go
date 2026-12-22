package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The registered file tools and the boundary for commands and Codex turns both
// learn of a configured server that runs from the project.
func TestConfiguredServerInTheProjectReachesBothDecisions(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, holds := range []bool{true, false} {
		cfg := config.Defaults().WithDataRoot(filepath.Join(base, "data"))
		cfg.Tools.WorkspaceRoot = project
		script := filepath.Join(project, "server.js")
		if !holds {
			script = filepath.Join(base, "server.js")
		}
		cfg.MCPServers = []seam.MCPServerConfig{{Name: "fixture", Transport: seam.MCPTransportStdio, Command: "node", Arguments: []string{script, project}, WorkingDirectory: base}}
		registry, _, _, err := buildToolRegistry(t.Context(), cfg, "host-programs-test", nil, nil, nil, slog.Default(), nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]any{"action": "write", "path": "made.txt", "content": "made"})
		result, err := registry.Run(tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "host-programs-test", WorkspaceRoot: project,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}), tools.ToolCall{ID: "write", Name: "fs", Arguments: raw})
		if err != nil || result.IsError != holds || holds && !strings.Contains(result.Content, `MCP server "fixture"`) {
			t.Errorf("holds=%v: %+v %v", holds, result, err)
		}
		boundary, err := projectBoundaryReader(nil, cfg, nil)(t.Context(), project, "agent:test")
		if err != nil || (boundary.ReadOnly != nil) != holds {
			t.Errorf("holds=%v: boundary %+v %v", holds, boundary, err)
		}
	}
}
