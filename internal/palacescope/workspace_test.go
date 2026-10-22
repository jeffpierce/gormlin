package palacescope

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNamedProfilePersonalRolePrecedesIdentityFallback(t *testing.T) {
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "seed", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"profile-personal", "explicit-personal"} {
		if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-" + name, Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	roles := seam.PalaceBootstrapScope{Personal: "profile-personal", Shared: "seed"}
	if _, err := store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: "identity", Roles: &roles}}); err != nil {
		t.Fatal(err)
	}
	service := palace.NewBootstrapService(store, store, nil)

	for _, tc := range []struct {
		name     string
		override *seam.PalaceBootstrapScope
		want     string
	}{
		{name: "profile baseline", want: "profile-personal"},
		{name: "explicit role override", override: &seam.PalaceBootstrapScope{Personal: "explicit-personal"}, want: "explicit-personal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route, err := ResolveWorkspaceBootstrap(ctx, "", service,
				seam.PalaceBootstrapRequest{Profile: "identity", Scope: tc.override}, "agent-identity")
			if err != nil {
				t.Fatal(err)
			}
			if route.ResolvedScope.Personal != tc.want || route.PersonalDatabase != tc.want {
				t.Fatalf("identity fallback displaced the selected personal role: route=%+v want=%q", route, tc.want)
			}
		})
	}
}
