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
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
