package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestRegisteredProjectFileReads(t *testing.T) {
	base := t.TempDir()
	project, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
	t.Setenv("HOME", project)
	t.Setenv("USERPROFILE", project)
	for path, content := range map[string]string{
		filepath.Join(project, "note.txt"):        "project note",
		filepath.Join(project, ".ssh", "fixture"): "fixture credential",
		filepath.Join(outside, "note.txt"):        "outside note",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cfg := config.Defaults().WithDataRoot(filepath.Join(base, "data"))
	cfg.Tools.WorkspaceRoot = project
	ctx := context.Background()
	reg, _, _, err := buildToolRegistry(ctx, cfg, "project-boundary-test", nil, nil, nil, slog.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	execution := tools.ExecutionContext{
		OperationID:   "project-boundary-test",
		WorkspaceRoot: project,
		PermissionTier: seam.ResolvedPermissionTier{
			Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceConversation,
		},
	}
	run := func(id string, arguments map[string]any, want, withheld string) {
		t.Helper()
		raw, err := json.Marshal(arguments)
		if err != nil {
			t.Fatal(err)
		}
		got, err := reg.Run(tools.WithExecutionContext(ctx, execution), tools.ToolCall{ID: id, Name: "fs", Arguments: raw})
		if err != nil || got.IsError != (withheld != "") || !strings.Contains(got.Content, want) ||
			(withheld != "" && strings.Contains(got.Content, withheld)) {
			t.Fatalf("%s: result=%+v err=%v", id, got, err)
		}
		t.Logf("%s: %s", id, want)
	}
	run("inside", map[string]any{"action": "read", "path": "note.txt"}, "project note", "")
	run("outside", map[string]any{"action": "read", "path": filepath.Join(outside, "note.txt")},
		"project_read_boundary, outside", "outside note")
	run("credential", map[string]any{"action": "read", "path": filepath.Join(".ssh", "fixture")},
		"project_read_credential_location, ssh_keys", "fixture credential")
	run("glob-root", map[string]any{"action": "list", "pattern": filepath.Join(".ssh", "*")},
		"project_read_credential_location, ssh_keys", "fixture credential")

	if runtime.GOOS != "windows" {
		return
	}
	// Replace the admitted project directory before the registered handler
	// starts. It must still compare against the original directory's identity.
	execution.EnterTool = func(context.Context, string, bool) (func(context.Context) error, error) {
		if err := os.Rename(project, project+"-original"); err != nil {
			return nil, err
		}
		if output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", project, outside).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, output)
		}
		return nil, nil
	}
	run("junction-swap", map[string]any{"action": "read", "path": "note.txt"},
		"project_read_boundary, link_outside", "outside note")
}
