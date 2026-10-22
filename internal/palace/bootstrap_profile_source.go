package palace

// bootstrap_profile_source.go — compatibility adapter from a config reader to
// ProfileSource. Production composition now uses Store.PalaceProfiles so the
// native Palace catalog owns routing.
//
// W-native; no quarry provenance. The quarry converted its config slice to a
// registry once at MCP face bring-up with no revision and no live edit (quarry
// cmd/gormlin/setup_mcpserver.go, and quarry internal/config/schema.go:455-457:
// "Adding or renaming a profile requires a gormlin restart"). Nothing is lifted.
//
// Named split of internal/palace/bootstrap.go at the ProfileSource boundary, for
// CLAUDE.md's 300-line bound. bootstrap.go declares the interface and says why it
// is injected; this file is the implementation over the configuration authority's
// stored value, reached through a reader function so internal/palace never imports
// internal/config (nothing in this package does, and ADR-0002's direction of
// dependency is the reason).
//
// A profile with Roles maps each whole database name to the same-named
// ScopeProfile field. A profile without Roles remains an explicit unresolved
// refusal; no role is derived from its Databases list or its profile name.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PalaceProfileReader supplies the stored `palace.profiles` list and the exact
// configuration revision it was read at. cmd/gormlin passes a closure over the one
// configuration authority; a test passes a fixed list. It is a function rather than
// an interface for the same reason SimilarityPolicyReader is: one method, one
// caller, and no package boundary to cross.
type PalaceProfileReader func(ctx context.Context) ([]seam.PalaceProfile, uint64, error)

// ConfigProfileSource is the ProfileSource over the configuration authority's
// stored value. A nil reader behaves exactly as a nil ProfileSource does
// (bootstrap.go's contract: "a configured install with zero profiles"), so a host
// that has not wired one is not a special case anywhere downstream.
type ConfigProfileSource struct {
	read PalaceProfileReader
}

var _ ProfileSource = (*ConfigProfileSource)(nil)

// NewConfigProfileSource returns a ProfileSource over read.
func NewConfigProfileSource(read PalaceProfileReader) *ConfigProfileSource {
	return &ConfigProfileSource{read: read}
}

// PalaceProfiles reports the registry and the revision it was captured at.
//
// Every configured profile appears in the registry with its exact name and
// revision. A Roles pointer maps its six whole database names directly; a
// profile without Roles keeps an empty route and the explicit unresolved refusal.
func (s *ConfigProfileSource) PalaceProfiles(ctx context.Context) (ProfileRegistry, uint64, error) {
	if s == nil || s.read == nil {
		return nil, 0, nil
	}
	profiles, revision, err := s.read(ctx)
	if err != nil {
		return nil, 0, err
	}
	registry := make(ProfileRegistry, len(profiles))
	for _, profile := range profiles {
		route := ScopeProfile{}
		if profile.Roles != nil {
			route = ScopeProfile{Personal: profile.Roles.Personal, Shared: profile.Roles.Shared, About: profile.Roles.About,
				Project: profile.Roles.Project, Sessions: profile.Roles.Sessions, Handoff: profile.Roles.Handoff, RolesConfigured: true}
		}
		registry[profile.Name] = route
	}
	return registry, revision, nil
}

// ProfileRoleRoutingUnresolved is the refusal a caller receives for a profile that
// exists and whose per-role routing the stored shape does not carry. It is a
// refusal and not an empty routing because an empty routing asserts "this profile
// selects nothing", which is an unobserved state (CLAUDE.md: "show state, never
// assert an unobserved state").
//
// It is exported so the scoped-bootstrap wiring owner can name the same state at
// its own boundary without respelling the cause token, and it is classified by
// projection_error_cause.go's table like every other refusal in this package.
func ProfileRoleRoutingUnresolved(name string, configured []string) error {
	return projectionRefused(
		"Palace bootstrap profile "+name+" is configured but carries no per-role database routing: "+
			"palace.profiles stores {name, databases, standing} and bootstrap routes six named roles "+
			"(personal, shared, about, project, sessions, handoff). Pass an explicit \"scope\" object "+
			"naming the roles you want. Configured profiles are: "+joinProfileNames(configured)+".",
		seam.PalaceProfileRoleRoutingUnresolved)
}

// joinProfileNames renders the configured names for the refusal above. It reports
// "none" rather than an empty string so the sentence is readable on an install that
// has no profiles at all.
func joinProfileNames(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	out := names[0]
	for _, name := range names[1:] {
		out += ", " + name
	}
	return out
}
