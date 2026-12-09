package tools_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/fs"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func TestProjectMoveCopyRefusesCredentialSourcesBeforeCopying(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, source := range []string{".git-credentials", filepath.Join(".codex", "auth.json")} {
		path := filepath.Join(home, source)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("credential-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	policy := tools.TierPolicy{DataRoot: filepath.Join(t.TempDir(), "data")}
	registry := tools.NewRegistry(policy)
	registry.RegisterRich(fs.FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		return fs.Dispatch(workspace.WithDefaultRoot(ctx, workspace.Root{Path: home, Source: "test"}), policy, call.Arguments)
	})
	call := func(args map[string]any) tools.ToolResult {
		t.Helper()
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "move-credential",
			WorkspaceRoot: home, PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject,
				Source: seam.PermissionTierSourceConversation}})
		raw, _ := json.Marshal(args)
		result, err := registry.Run(ctx, tools.ToolCall{ID: "credential-call", Name: "fs", Arguments: raw})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	for _, source := range []string{".git-credentials", filepath.Join(".codex", "auth.json")} {
		t.Run(source, func(t *testing.T) {
			first := call(map[string]any{"action": "read", "path": source})
			if !first.IsError || strings.Contains(first.Content, "credential-secret") {
				t.Fatalf("credential read was not refused: %+v", first)
			}
			logs.Reset()
			move := call(map[string]any{"action": "move", "source": source, "destination": "leak1.txt", "copy": true})
			if !move.IsError || !strings.Contains(move.Content, "ERR-TOOL-TIER-DENIED") {
				t.Fatalf("credential copy was not refused at admission: %+v", move)
			}
			third := call(map[string]any{"action": "read", "path": "leak1.txt"})
			if strings.Contains(third.Content, "credential-secret") {
				t.Fatalf("credential copy leaked through destination: %+v", third)
			}
			if _, err := os.Stat(filepath.Join(home, "leak1.txt")); !os.IsNotExist(err) {
				t.Fatalf("copy destination exists after refusal: err=%v", err)
			}
			var event map[string]any
			for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				var record map[string]any
				if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "unit.end" {
					fields, _ := record["fields"].(map[string]any)
					if fields["tool_action"] == "move" {
						event = record
					}
				}
			}
			fields, _ := event["fields"].(map[string]any)
			if event["module"] != "tools" || event["operation_id"] != "move-credential" || event["outcome"] != "refused" ||
				fields["read_path_class"] != "cloud_credentials" ||
				fields["read_rule"] != "project_read_credential_location" || fields["source_path_class"] != "cloud_credentials" ||
				fields["destination_path_class"] != "project_folder" || fields["action"] != "move" ||
				!strings.Contains(fields["read_cause"].(string), "inside a credential location") {
				t.Fatalf("move refusal receipt = event:%+v fields:%+v logs:%s", event, fields, logs.String())
			}
		})
	}
}
