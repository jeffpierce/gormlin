package palace

// bootstrap_profile_source_test.go — exact role mapping and omitted-versus-explicit
// Roles presence for the configuration-backed ProfileSource.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func storedProfiles() []seam.PalaceProfile {
	return []seam.PalaceProfile{
		{Name: "rpg", Databases: []string{"rpg_project", "rpg_sessions"}, Standing: true},
		{Name: "ops", Databases: []string{"ops"}},
	}
}

func profileSourceOver(profiles []seam.PalaceProfile, revision uint64) *ConfigProfileSource {
	return NewConfigProfileSource(func(context.Context) ([]seam.PalaceProfile, uint64, error) {
		return profiles, revision, nil
	})
}

// Every stored profile is IN the registry, under its own name, with the revision it was
// read at (ruling 24: "captured with its revision at operation start"). Being in the
// registry is what makes lookup answer truthfully and what makes the refusal text list
// the names an operator actually has.
func TestConfigProfileSourceReportsEveryStoredProfileAndItsRevision(t *testing.T) {
	registry, revision, err := profileSourceOver(storedProfiles(), 11).PalaceProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if revision != 11 {
		t.Errorf("revision = %d, want the revision the list was read at (11)", revision)
	}
	names := registry.Names()
	if len(names) != 2 || names[0] != "ops" || names[1] != "rpg" {
		t.Fatalf("registry names = %v, want both stored profiles (sorted)", names)
	}
	if _, err := registry.lookup("rpg"); err != nil {
		t.Errorf("a configured profile did not resolve: %v", err)
	}
	if _, err := registry.lookup("absent"); err == nil {
		t.Error("an unconfigured profile resolved")
	}
}

func TestConfigProfileSourceMapsAllSixExplicitRolesWithoutDerivingNames(t *testing.T) {
	profiles := []seam.PalaceProfile{{Name: "agent", Databases: []string{"legacy-list-entry"}, Roles: &seam.PalaceBootstrapScope{
		Personal: "person_db", Shared: "club-db", About: "operator_notes", Project: "repo_2026",
		Sessions: "session_store", Handoff: "next_instance",
	}}}
	registry, _, err := profileSourceOver(profiles, 12).PalaceProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := ScopeProfile{Personal: "person_db", Shared: "club-db", About: "operator_notes", Project: "repo_2026", Sessions: "session_store", Handoff: "next_instance", RolesConfigured: true}
	if got, err := registry.lookup("agent"); err != nil || got != want {
		t.Fatalf("profile route = %+v, err=%v; want exact six-role mapping %+v", got, err, want)
	}
}

func TestExplicitEmptyRolesRemainDistinctFromOmittedRoles(t *testing.T) {
	profiles := []seam.PalaceProfile{{Name: "empty", Roles: &seam.PalaceBootstrapScope{}}}
	registry, _, err := profileSourceOver(profiles, 13).PalaceProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	route, err := registry.lookup("empty")
	if err != nil || !route.RolesConfigured || !route.isEmpty() {
		t.Fatalf("explicit empty Roles projected as %+v, err=%v; want present-but-empty", route, err)
	}
	service := NewBootstrapService(nil, profileSourceOver(profiles, 13), nil)
	_, _, err = service.resolveRoute(context.Background(), seam.PalaceBootstrapRequest{Profile: "empty"})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "bootstrap_routing_required" || !strings.Contains(typed.Message, "explicitly assigns no role databases") {
		t.Fatalf("explicit empty Roles refusal = %#v; want profile-specific empty-routing refusal", err)
	}
}

// A nil reader behaves exactly as a nil ProfileSource does — "a configured install with
// zero profiles" — so a host that has not wired one is not a special case downstream.
func TestANilProfileReaderIsAnInstallWithNoProfiles(t *testing.T) {
	for _, source := range []*ConfigProfileSource{nil, NewConfigProfileSource(nil)} {
		registry, revision, err := source.PalaceProfiles(context.Background())
		if err != nil || len(registry) != 0 || revision != 0 {
			t.Fatalf("a nil reader gave registry %v, revision %d, err %v", registry, revision, err)
		}
	}
}

// A READ FAILURE propagates rather than reporting an empty install: "this gormlin has
// no profiles configured" and "the profile registry could not be read" are different
// states and the second must not be told as the first.
func TestAProfileReadFailurePropagates(t *testing.T) {
	want := errors.New("authority unavailable")
	source := NewConfigProfileSource(func(context.Context) ([]seam.PalaceProfile, uint64, error) {
		return nil, 0, want
	})
	if _, _, err := source.PalaceProfiles(context.Background()); !errors.Is(err, want) {
		t.Fatalf("a failed read reported %v, want the reader's own error", err)
	}
}

// A profile with Roles omitted keeps the named role-routing refusal.
func TestANamedProfileWithNoRoleRoutingRefusesByName(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	service := NewBootstrapService(store, profileSourceOver(storedProfiles(), 11), slog.New(slog.DiscardHandler))
	_, err = service.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "rpg"})
	if err == nil {
		t.Fatal("a profile with no role routing produced an orientation")
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("the refusal is not typed: %#v", err)
	}
	if typed.UnderlyingCause.Type != seam.PalaceProfileRoleRoutingUnresolved {
		t.Fatalf("cause = %q, want %q", typed.UnderlyingCause.Type, seam.PalaceProfileRoleRoutingUnresolved)
	}
	if typed.CauseType != seam.RefusalMalformedRequest {
		t.Errorf("cause_type = %q, want malformed-request", typed.CauseType)
	}
	// The message names the configured profiles, the six roles, and the way out.
	for _, want := range []string{"rpg", "ops", "personal", "handoff", "scope"} {
		if !strings.Contains(typed.Message, want) {
			t.Errorf("the refusal does not mention %q: %s", want, typed.Message)
		}
	}
}

// An EXPLICIT SCOPE still works alongside a configured profile: the overlay covers
// every role the profile could not supply, so the field being unable to carry a routing
// does not make the profile parameter poisonous.
func TestAnExplicitScopeOverlaysAProfileWithNoRouting(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	service := NewBootstrapService(store, profileSourceOver(storedProfiles(), 11), slog.New(slog.DiscardHandler))
	resp, err := service.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "rpg",
		Scope: &seam.PalaceBootstrapScope{Project: "main"}})
	if err != nil {
		t.Fatalf("an explicit scope beside a configured profile refused: %v", err)
	}
	if resp.ConfigRevision != 11 {
		t.Errorf("config_revision = %d, want the revision the registry was read at", resp.ConfigRevision)
	}
}

// An UNKNOWN profile keeps its own distinct refusal: it is not the same state as a
// configured profile with no routing, and collapsing the two would hide a typo.
func TestAnUnknownProfileKeepsItsOwnRefusal(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	service := NewBootstrapService(store, profileSourceOver(storedProfiles(), 11), slog.New(slog.DiscardHandler))
	_, err = service.Bootstrap(ctx, seam.PalaceBootstrapRequest{Profile: "nope"})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "bootstrap_unknown_profile" {
		t.Fatalf("an unknown profile refused with %v, want bootstrap_unknown_profile", err)
	}
	if typed.CauseType != seam.RefusalTargetNotFound {
		t.Errorf("cause_type = %q, want target-not-found", typed.CauseType)
	}
}
