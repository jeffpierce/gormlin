package bridge

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBootstrapBridgeUsesHostWorkspaceProfileAndNamedOverride(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	databaseRoot := filepath.Join(root, "store")
	store, err := palace.Open(ctx, databaseRoot, "identity-personal", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	markers := map[string]string{
		"identity-personal": "PERSONAL", "identity-shared": "SHARED", "identity-about": "BASE-ABOUT",
		"local-project": "LOCAL-PROJECT", "local-sessions": "LOCAL-SESSIONS", "local-handoff": "LOCAL-HANDOFF",
		"override-about": "OVERRIDE-ABOUT",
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
	post := sendQuery(t, Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1,
		PrincipalID: "principal-1", HostID: "host-1"}, Lanes: NewLanes(DefaultLaneConfig(), nil),
		PalaceBootstrap: palace.NewBootstrapService(store, store, nil), PalaceBootstrapWorkspaceRoot: workspaceRoot},
		SchemaPalaceBootstrap, map[string]any{"scope": map[string]any{"about": "override-about"}})
	response, ok := replyInner(t, post).(seam.PalaceBootstrapResponse)
	if !ok {
		t.Fatalf("reply type = %T, want bootstrap response", replyInner(t, post))
	}
	if !response.Complete || response.Scope.Personal != "identity-personal" || response.Scope.Shared != "identity-shared" ||
		response.Scope.About != "override-about" || response.Scope.Project != "local-project" ||
		response.Scope.Sessions != "local-sessions" || response.Scope.Handoff != "local-handoff" ||
		len(response.Recent) != 1 || response.Recent[0].Subject != "PERSONAL" ||
		len(response.Shared) != 1 || response.Shared[0].Subject != "SHARED" ||
		len(response.About) != 1 || response.About[0].Subject != "OVERRIDE-ABOUT" ||
		len(response.Project) != 1 || response.Project[0].Subject != "LOCAL-PROJECT" ||
		len(response.Sessions) != 1 || response.Sessions[0].Subject != "LOCAL-SESSIONS" ||
		response.Handoff == nil || response.Handoff.Subject != "LOCAL-HANDOFF" {
		t.Fatalf("bridge did not apply workspace/profile precedence and one named override: %+v", response)
	}
}
