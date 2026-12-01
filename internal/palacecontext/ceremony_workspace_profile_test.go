package palacecontext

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

func TestWorkspaceProfileFallbackDoesNotExpandAutomaticContext(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".palace.toon"), []byte("profile: typo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := palace.Open(ctx, t.TempDir(), "personal", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-about", Name: "about"}); err != nil {
		t.Fatal(err)
	}
	setup := seam.PalaceBootstrapScope{About: "about"}
	if _, err := store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: seam.PalaceSetupProfile, Roles: &setup}}); err != nil {
		t.Fatal(err)
	}
	service := New(palace.NewBootstrapService(store, store, nil), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	prepared, err := service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{
		Bootstrap: true, WorkspaceRoot: root, Database: "personal",
	})
	if err == nil || prepared.BootstrapRead || prepared.RoutingStatus != "workspace_route_invalid" || prepared.MissingRoleCount != 6 {
		t.Fatalf("unknown workspace profile expanded automatic context: prepared=%+v err=%v", prepared, err)
	}
}
