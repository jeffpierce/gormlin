package palace

// bootstrap_scope.go — database routing for scoped Palace bootstrap.
//
// PROVENANCE: ported from
// internal/agent/tools/palace/palace_bootstrap_scope.go at gormlin-app commit
// db473fe6225d9a91db429be4e9971df576db17d7, 2026-09-21. Carried verbatim at
// the type seam: ScopeProfile's six roles, the scopeField role table that
// forces every operation to cover all roles, dbNameOK, overlay, validate,
// isEmpty and ProfileRegistry.lookup's hard error listing the configured
// names (contracts/catalog/palace-port-manifest.v1.md, palace-scoped-
// bootstrap.v1.md section, row 2).
//
// Divergences from the quarry file, by ruling number:
//   - legacyScope and the whole single-stem <base>/<base>_handoff/
//     <base>_sessions derivation are dropped: r52 forbids the automatic
//     selection they perform (palace-scoped-bootstrap.v1.md).
//   - The registry reads W's configuration authority under palace.profiles,
//     captured with its revision at operation start. Optional Roles presence
//     is retained separately from its six string values.
//   - parseScope's own unknown-key refusal over a raw map does not port: the
//     routing input is now the typed seam.PalaceBootstrapScope wire struct,
//     so an unknown role key is refused by strict JSON decoding at the wire
//     boundary ("Strict JSON decoding... unknown and trailing fields
//     refused", palace-scoped-bootstrap.v1.md) rather than by a runtime map
//     walk here. scopeFromWire below replaces parseScope; toWire replaces
//     asMap, returning the typed wire scope for the response's echo.
//   - scopeRoleDoc/scopeSchemaProperties (the quarry's MCP tool-schema
//     generation) do not port: tool registration is a different leaf's file,
//     outside this manifest row.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ScopeProfile names the palace databases a single bootstrap call reads.
// Every field is a database name, never a stem: nothing in this file
// concatenates.
type ScopeProfile struct {
	Personal string // felt memories, methodology, identity
	Shared   string // events belonging to more than one participant
	About    string // notes about the operator
	Project  string // the working log for this workspace
	Sessions string // session-summary log
	Handoff  string // letters to the next instance; the only db read in full
	// RolesConfigured distinguishes an explicit all-empty Roles object from an
	// omitted object. It is metadata for profile resolution, not a seventh role.
	RolesConfigured bool
}

// scopeField binds a wire role name to its field. Everything that must cover
// all six roles — overlay, validate, isEmpty, the response echo — walks
// fields(), so a seventh role cannot be added to some of those operations and
// forgotten in the others.
type scopeField struct {
	role string
	ptr  *string
}

func (s *ScopeProfile) fields() []scopeField {
	return []scopeField{
		{"personal", &s.Personal},
		{"shared", &s.Shared},
		{"about", &s.About},
		{"project", &s.Project},
		{"sessions", &s.Sessions},
		{"handoff", &s.Handoff},
	}
}

// dbNameOK constrains database names to what can safely become a file on disk
// and a key in the catalog. It is deliberately narrower than what the catalog
// otherwise accepts: a bootstrap that quietly tolerated "../other" would let a
// routing typo escape the palace directory entirely.
var dbNameOK = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// scopeFromWire reads the caller's typed scope object. A nil scope is the
// zero ScopeProfile, i.e. "no explicit scope supplied".
func scopeFromWire(in *seam.PalaceBootstrapScope) ScopeProfile {
	if in == nil {
		return ScopeProfile{}
	}
	return ScopeProfile{
		Personal: strings.TrimSpace(in.Personal),
		Shared:   strings.TrimSpace(in.Shared),
		About:    strings.TrimSpace(in.About),
		Project:  strings.TrimSpace(in.Project),
		Sessions: strings.TrimSpace(in.Sessions),
		Handoff:  strings.TrimSpace(in.Handoff),
	}
}

// toWire renders the resolved routing for the response. This is the
// denominator the verification contract asks for: the caller can see exactly
// which databases the payload was assembled from instead of inferring it.
func (s ScopeProfile) toWire() seam.PalaceBootstrapScope {
	return seam.PalaceBootstrapScope{
		Personal: s.Personal, Shared: s.Shared, About: s.About,
		Project: s.Project, Sessions: s.Sessions, Handoff: s.Handoff,
	}
}

// overlay returns base with every non-empty field of over substituted in.
// Used for profile + scope together: the registry supplies the baseline, the
// explicit object wins per role.
func (s ScopeProfile) overlay(over ScopeProfile) ScopeProfile {
	out := s
	fields := out.fields()
	overFields := over.fields()
	for i := range fields {
		if v := *overFields[i].ptr; v != "" {
			*fields[i].ptr = v
		}
	}
	return out
}

// validate rejects unusable database names before any read happens.
func (s ScopeProfile) validate() error {
	local := s
	for _, f := range local.fields() {
		name := *f.ptr
		if name == "" {
			continue
		}
		if !dbNameOK.MatchString(name) {
			return fmt.Errorf("scope role %q names database %q, which is not a valid palace database name. Use letters, digits, underscores and hyphens only (starting with a letter or digit), 64 characters or fewer", f.role, name)
		}
	}
	return nil
}

// isEmpty reports whether the caller supplied no routing at all.
func (s ScopeProfile) isEmpty() bool {
	local := s
	for _, f := range local.fields() {
		if *f.ptr != "" {
			return false
		}
	}
	return true
}

// ProfileRegistry maps operator-declared profile names to routings. It is
// supplied at construction from the configuration authority's palace.profiles
// field (ruling 24); a nil or empty registry means "no named profiles on this
// install", which makes profile an error rather than a silent miss.
type ProfileRegistry map[string]ScopeProfile

// lookup resolves a profile name. The error names every profile the install
// actually has, because the most likely cause of a miss is a session guessing
// a name from a repo it is sitting in.
func (r ProfileRegistry) lookup(name string) (ScopeProfile, error) {
	if len(r) == 0 {
		return ScopeProfile{}, fmt.Errorf("this gormlin has no palace bootstrap profiles configured, so profile %q cannot be resolved. Configure one under palace.profiles, or pass an explicit \"scope\" object instead", name)
	}
	p, ok := r[name]
	if !ok {
		return ScopeProfile{}, fmt.Errorf("no palace bootstrap profile named %q is configured. Configured profiles are: %s. Pass an explicit \"scope\" object if this workspace has no profile yet", name, strings.Join(r.Names(), ", "))
	}
	return p, nil
}

// Names lists configured profiles, sorted for stable error text and for the
// bring-up log line that tells an operator which profiles actually loaded.
func (r ProfileRegistry) Names() []string {
	out := make([]string, 0, len(r))
	for k := range r {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
