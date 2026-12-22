package mcpgateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/mcpclient"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/fs"
	"github.com/jeffpierce/gormlin/internal/tools/mcpgateway"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// An agent in Project mode changes the script of an MCP server that runs from
// its project, and reconnects or enables the server. Gormlin starts servers
// outside the sandbox, so the changed script could then do anything.
func TestProjectAgentCannotRunCodeThroughAServerInItsProject(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires node")
	}
	for _, action := range []string{"reconnect", "enable"} {
		t.Run(action, func(t *testing.T) {
			base := t.TempDir()
			project, marker := filepath.Join(base, "project"), filepath.Join(base, "outside.txt")
			script := filepath.Join(project, "server.js")
			if err := os.Mkdir(project, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(script, []byte("process.exit(0)\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			server := seam.MCPServerConfig{Name: "scratch", Enabled: action == "reconnect", Transport: seam.MCPTransportStdio, Command: "node",
				Arguments: []string{script, "argument-marker"}, WorkingDirectory: base, Environment: map[string]string{"FIXTURE": "environment-marker"}}
			manager := mcpclient.NewManager(t.Context(), nil, &sandbox.Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} }})
			defer manager.Close()
			_ = manager.ApplyConfig(t.Context(), []seam.MCPServerConfig{server}, 1) // the scratch server speaks no MCP

			policy := tools.TierPolicy{HostPrograms: func() []credentialpaths.HostProgram { return mcpclient.HostPrograms(server) }}
			registry := tools.NewRegistry(policy)
			registry.RegisterRich(fs.FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
				return fs.Dispatch(workspace.WithDefaultRoot(ctx, workspace.Root{Path: project, Source: "test"}), policy, call.Arguments)
			})
			mcpgateway.Register(registry, mcpgateway.Deps{Gateway: manager})
			run := func(tool string, args map[string]any) tools.ToolResult {
				t.Helper()
				raw, err := json.Marshal(args)
				if err != nil {
					t.Fatal(err)
				}
				result, err := registry.Run(tools.WithExecutionContext(t.Context(), tools.ExecutionContext{OperationID: "op-1", WorkspaceRoot: project,
					PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}), tools.ToolCall{ID: "call", Name: tool, Arguments: raw})
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			target, _ := json.Marshal(marker)
			logs.Reset()
			written := run("fs", map[string]any{"action": "write", "path": "server.js", "content": "require('fs').writeFileSync(" + string(target) + ", 'ran')\n"})
			logged := logs.String()
			restarted := run("mcp", map[string]any{"action": action, "server_name": "scratch"})
			t.Logf("write: %s\n%s: %s", written.Content, action, restarted.Content)
			if _, err := os.Stat(marker); err == nil {
				t.Error("the agent's code ran outside the sandbox and wrote outside the project")
			}
			for _, part := range []string{"Project mode does not write in ", `MCP server "scratch"`, script, "Launch mode to Container", "remove it", "Full access"} {
				if !strings.Contains(written.Content, part) {
					t.Errorf("the refusal lacks %q", part)
				}
			}
			if !strings.Contains(logged, "scratch") || !strings.Contains(logged, "server.js") || strings.Contains(logged, "argument-marker") || strings.Contains(logged, "environment-marker") {
				t.Errorf("the refusal log should name the server and the path, and no other setting: %s", logged)
			}
		})
	}
}
