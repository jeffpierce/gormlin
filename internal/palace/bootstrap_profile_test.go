package palace

// bootstrap_profile_test.go — profile-routing tests for scoped Palace
// bootstrap, split out of bootstrap_scope_test.go at CLAUDE.md's 300-line
// bound (see that file's header for the full provenance/adaptation note this
// split shares).
//
// PROVENANCE: adapted from
// internal/agent/tools/palace/palace_bootstrap_scope_test.go at gormlin-app
// commit db473fe6225d9a91db429be4e9971df576db17d7, 2026-09-21, minus every
// legacyScope case. TestBootstrapTool_ScopeRoutesEachRoleToItsOwnDatabase,
// TestBootstrapTool_UnknownProfileErrorsRatherThanFallingBack,
// TestBootstrapTool_ScopeOverridesProfilePerRole and
// TestBootstrapTool_ScopedModeCreatesNothing all used profile/scope routing
// already, not legacy mode, so they port with only the type-seam adaptation
// (execJSON's map params become seam.PalaceBootstrapRequest values).

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestBootstrap_ScopeRoutesEachRoleToItsOwnDatabase asserts the six roles
// land in six distinct response arms with no leakage between them.
func TestBootstrap_ScopeRoutesEachRoleToItsOwnDatabase(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "test", "life", "jeff", "rpg_project", "rpg_sessions", "rpg_handoff")
	mustSaveMemory(t, store, "test", "personal subject", "p")
	mustSaveMemory(t, store, "life", "shared subject", "s")
	mustSaveMemory(t, store, "jeff", "about subject", "a")
	mustSaveMemory(t, store, "rpg_project", "project subject", "pr")
	mustSaveMemory(t, store, "rpg_sessions", "sessions subject", "se")
	mustSaveMemory(t, store, "rpg_handoff", "handoff subject", "h")

	profiles := ProfileRegistry{"rpg": ScopeProfile{
		Personal: "test", Shared: "life", About: "jeff",
		Project: "rpg_project", Sessions: "rpg_sessions", Handoff: "rpg_handoff",
	}}
	svc := NewBootstrapService(store, staticProfiles{registry: profiles, revision: 7}, slog.Default())
	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "rpg"})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if resp.Profile != "rpg" || resp.ConfigRevision != 7 {
		t.Errorf("profile/config_revision = %q/%d, want rpg/7", resp.Profile, resp.ConfigRevision)
	}
	check := func(name string, stubs []seam.PalaceBootstrapStub, wantSubject string) {
		t.Helper()
		if len(stubs) == 0 || stubs[0].Subject != wantSubject {
			t.Errorf("%s = %+v, want first subject %q", name, stubs, wantSubject)
		}
	}
	check("recent", resp.Recent, "personal subject")
	check("shared", resp.Shared, "shared subject")
	check("about", resp.About, "about subject")
	check("project", resp.Project, "project subject")
	check("sessions", resp.Sessions, "sessions subject")
	if len(resp.Sessions) > 0 && resp.Sessions[0].MemoryType != "" {
		t.Errorf("sessions[0].memory_type = %q, want empty: sessions entries are homogeneous", resp.Sessions[0].MemoryType)
	}
	if len(resp.Project) > 0 && resp.Project[0].MemoryType == "" {
		t.Errorf("project[0].memory_type is empty, want it populated: project entries differ in kind")
	}
	if resp.Scope.Project != "rpg_project" || resp.Scope.Handoff != "rpg_handoff" {
		t.Errorf("scope echo = %+v, want project rpg_project / handoff rpg_handoff", resp.Scope)
	}
}

// TestBootstrap_UnknownProfileErrorsRatherThanFallingBack guards the worst
// available failure: a typo'd profile name resolving to some other routing
// under a success response.
func TestBootstrap_UnknownProfileErrorsRatherThanFallingBack(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "test_handoff", "rpg_handoff")
	mustSaveMemory(t, store, "test_handoff", "personal handoff", "PERSONAL HANDOFF BODY")
	mustSaveMemory(t, store, "rpg_handoff", "rpg handoff", "RPG HANDOFF BODY")
	profiles := ProfileRegistry{"rpg": ScopeProfile{Handoff: "rpg_handoff"}}
	svc := NewBootstrapService(store, staticProfiles{registry: profiles}, slog.Default())

	// POSITIVE CONTROL — the known profile resolves and reads the rpg handoff.
	ok, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "rpg"})
	if err != nil || ok.Handoff == nil || ok.Handoff.Content != "RPG HANDOFF BODY" {
		t.Fatalf("ARMING FAILED: known profile handoff = %+v, %v", ok.Handoff, err)
	}

	_, err = svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "rpgg"})
	wantErrContains(t, err, `no palace bootstrap profile named "rpgg"`)
	wantErrContains(t, err, "Configured profiles are: rpg")

	noProfiles := NewBootstrapService(store, staticProfiles{}, slog.Default())
	_, err = noProfiles.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "rpg"})
	wantErrContains(t, err, "has no palace bootstrap profiles configured")

	nilSource := NewBootstrapService(store, nil, slog.Default())
	_, err = nilSource.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "rpg"})
	wantErrContains(t, err, "has no palace bootstrap profiles configured")
}

// TestBootstrap_ScopeOverridesProfilePerRole asserts the two routing inputs
// compose instead of one silently winning wholesale.
func TestBootstrap_ScopeOverridesProfilePerRole(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "rpg_handoff", "rpg_handoff_v2", "rpg_project")
	mustSaveMemory(t, store, "rpg_handoff", "v1", "V1 BODY")
	mustSaveMemory(t, store, "rpg_handoff_v2", "v2", "V2 BODY")
	profiles := ProfileRegistry{"rpg": ScopeProfile{Handoff: "rpg_handoff", Project: "rpg_project"}}
	svc := NewBootstrapService(store, staticProfiles{registry: profiles}, slog.Default())

	base, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "rpg"})
	if err != nil || base.Handoff == nil || base.Handoff.Content != "V1 BODY" {
		t.Fatalf("ARMING FAILED: profile-only handoff = %+v, %v", base.Handoff, err)
	}

	merged, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{
		Profile: "rpg", Scope: &seam.PalaceBootstrapScope{Handoff: "rpg_handoff_v2"},
	})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if merged.Handoff == nil || merged.Handoff.Content != "V2 BODY" {
		t.Errorf("merged handoff = %+v, want V2 BODY (explicit scope must win)", merged.Handoff)
	}
	if merged.Scope.Project != "rpg_project" {
		t.Errorf("scope.project = %q, want rpg_project preserved from the profile", merged.Scope.Project)
	}
}

// TestBootstrap_ScopedModeCreatesNothing guards the typo hazard: a scoped
// call names roles by hand, and materializing a misspelled one would make the
// mistake permanently invisible.
func TestBootstrap_ScopedModeCreatesNothing(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "rpg_handoff")
	mustSaveMemory(t, store, "rpg_handoff", "rpg handoff", "RPG HANDOFF BODY")
	svc := NewBootstrapService(store, nil, slog.Default())

	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{
		Handoff: "rpg_handoff", Project: "rpg_projct", Sessions: "rpg_sessions",
	}})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if resp.Handoff == nil || resp.Handoff.Content != "RPG HANDOFF BODY" {
		t.Fatalf("ARMING FAILED: existing scoped db not read (handoff = %+v)", resp.Handoff)
	}
	if resp.Complete {
		t.Error("resp.Complete = true, want false: two named roles are unreadable")
	}

	names, err := store.DatabaseNames(ctx)
	if err != nil {
		t.Fatalf("DatabaseNames: %v", err)
	}
	for _, n := range names {
		if n == "rpg_projct" || n == "rpg_sessions" {
			t.Errorf("scoped bootstrap auto-created %q; a scoped read must create nothing", n)
		}
	}
}
