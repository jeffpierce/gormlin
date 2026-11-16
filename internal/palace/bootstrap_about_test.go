package palace

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type failingProfiles struct{}

func (failingProfiles) PalaceProfiles(context.Context) (ProfileRegistry, uint64, error) {
	return nil, 0, errors.New("palace: profile catalog has not been initialized")
}

// The setup profile routes the about role for every bootstrap that routes any
// role and leaves about empty; anything that routes about itself wins, and a
// call naming nothing still refuses.
func TestSetupProfileRoutesAnAboutRoleLeftEmpty(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "personal", "about", "notes")
	mustSaveMemory(t, store, "about", "prefers mornings", "a")
	registry := ProfileRegistry{seam.PalaceSetupProfile: {About: "about", RolesConfigured: true},
		"work": {Project: "notes", RolesConfigured: true}, "own": {About: "notes", RolesConfigured: true}}
	svc := NewBootstrapService(store, staticProfiles{registry: registry, revision: 4}, slog.Default())

	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Personal: "personal"}})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if resp.Scope.About != "about" || len(resp.About) != 1 || resp.About[0].Subject != "prefers mornings" || resp.ProfileRevision != 4 {
		t.Fatalf("personal-only route: about=%q stubs=%+v revision=%d, want the setup about read at revision 4", resp.Scope.About, resp.About, resp.ProfileRevision)
	}
	for _, row := range []struct {
		name string
		req  seam.PalaceBootstrapRequest
		want string
	}{
		{"explicit about wins", seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Personal: "personal", About: "notes"}}, "notes"},
		{"a named profile's about wins", seam.PalaceBootstrapRequest{Profile: "own"}, "notes"},
		{"a named profile without about gets the setup about", seam.PalaceBootstrapRequest{Profile: "work"}, "about"},
	} {
		scope, err := svc.ResolveBootstrapScope(ctx, row.req)
		if err != nil || scope.About != row.want {
			t.Errorf("%s: about = %q, %v; want %q", row.name, scope.About, err, row.want)
		}
	}
	if _, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{}); err == nil {
		t.Fatal("a call naming neither profile nor scope was routed by the setup about")
	}
}

// Without a setup profile (every install that predates it) nothing changes:
// about stays unrouted and the response names no profile revision; a registry
// that cannot be read refuses nothing.
func TestWithoutSetupProfileAboutStaysUnrouted(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "personal", "about")
	request := seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Personal: "personal"}}
	existing := NewBootstrapService(store, staticProfiles{registry: ProfileRegistry{"rpg": {About: "about", RolesConfigured: true}}, revision: 9}, slog.Default())
	resp, err := existing.Bootstrap(ctx, request)
	if err != nil || resp.Scope.About != "" || resp.ProfileRevision != 0 {
		t.Fatalf("existing install: about=%q revision=%d err=%v, want unrouted and unchanged", resp.Scope.About, resp.ProfileRevision, err)
	}
	unreadable := NewBootstrapService(store, failingProfiles{}, slog.Default())
	if resp, err := unreadable.Bootstrap(ctx, request); err != nil || resp.Scope.About != "" {
		t.Fatalf("unreadable registry: about=%q err=%v, want unrouted and no refusal", resp.Scope.About, err)
	}
}

// The about database is created, an empty one already there is used as it is,
// and one that holds memories is refused rather than adopted.
func TestEnsureAboutDatabase(t *testing.T) {
	ctx := context.Background()
	fresh := newBootstrapFixture(t, "personal")
	if outcome, err := fresh.EnsureAboutDatabase(ctx); err != nil || outcome != AboutDatabaseCreated {
		t.Fatalf("fresh: %q, %v; want created", outcome, err)
	}
	if outcome, err := fresh.EnsureAboutDatabase(ctx); err != nil || outcome != AboutDatabaseExistingEmpty {
		t.Fatalf("again: %q, %v; want existing_empty", outcome, err)
	}
	mustSaveMemory(t, fresh, "about", "someone's note", "n")
	if outcome, err := fresh.EnsureAboutDatabase(ctx); err == nil {
		t.Fatalf("an about database holding memories was adopted: %q", outcome)
	}
}
