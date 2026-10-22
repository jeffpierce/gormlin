package palacebootstrap

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestNoArgumentToolUsesWorkspaceProfileAndRoleOverrides(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	store, err := palace.Open(ctx, filepath.Join(root, "store"), "identity-personal", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	markers := map[string]string{
		"identity-personal": "PERSONAL", "identity-shared": "SHARED", "identity-about": "ABOUT",
		"local-project": "PROJECT", "local-sessions": "SESSIONS", "local-handoff": "HANDOFF",
	}
	for database, marker := range markers {
		if database != "identity-personal" {
			if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-" + database, Name: database}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.Set(ctx, database, seam.PalaceMemory{MemoryType: "note", Subject: marker, Content: marker}); err != nil {
			t.Fatal(err)
		}
	}
	base := seam.PalaceBootstrapScope{Personal: "identity-personal", Shared: "identity-shared", About: "identity-about",
		Project: "base-project", Sessions: "base-sessions", Handoff: "base-handoff"}
	if _, err := store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: "base", Roles: &base}}); err != nil {
		t.Fatal(err)
	}
	workspaceRoot := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	config := "profile: base\nproject: local-project\nsessions: local-sessions\nhandoff: local-handoff\n"
	if err := os.WriteFile(filepath.Join(workspaceRoot, ".palace.toon"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	execution := tools.WithExecutionContext(ctx, tools.ExecutionContext{WorkspaceRoot: workspaceRoot})
	result, err := Handler(palace.NewBootstrapService(store, store, log))(execution, tools.ToolCall{
		Name: FamilyName, Arguments: json.RawMessage(`{"action":"bootstrap"}`),
	})
	if err != nil || result.IsError {
		t.Fatalf("bootstrap tool failed: result=%+v err=%v", result, err)
	}
	out := decodeResult(t, result)
	response := out.Bootstrap
	if !response.Complete || response.Scope.Personal != "identity-personal" || response.Scope.Shared != "identity-shared" ||
		response.Scope.About != "identity-about" || response.Scope.Project != "local-project" ||
		response.Scope.Sessions != "local-sessions" || response.Scope.Handoff != "local-handoff" ||
		len(response.Recent) != 1 || response.Recent[0].Subject != "PERSONAL" ||
		len(response.Shared) != 1 || response.Shared[0].Subject != "SHARED" ||
		len(response.About) != 1 || response.About[0].Subject != "ABOUT" ||
		len(response.Project) != 1 || response.Project[0].Subject != "PROJECT" ||
		len(response.Sessions) != 1 || response.Sessions[0].Subject != "SESSIONS" ||
		response.Handoff == nil || response.Handoff.Subject != "HANDOFF" {
		t.Fatalf("tool did not use workspace profile routing: %+v", response)
	}
}
