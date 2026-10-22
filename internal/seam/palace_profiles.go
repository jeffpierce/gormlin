package seam

// palace_profiles.go — the `palace.profiles` stored shape.
//
// W-native; no quarry provenance header. The quarry's own profile row is
// `PalaceProfile{name, personal, shared, about, project, sessions, handoff}`
// (quarry internal/config/schema.go:479-487) — six named role fields. It is
// behavioral reference only and no line is lifted, because the prime ruled a
// DIFFERENT shape for W and the ruling wins: "`palace.profiles` config shape:
// list of `{name, databases: [string], standing: bool}`; default empty; owned
// by the configuration authority; the bootstrap leaf adds the catalog row"
// (docs/claude-code-palace-seam-rulings-2026-09-21.md, phase-2a additions,
// after ruling 24 "`palace.profiles` confirmed").
//
// Named split of internal/seam/palace_bootstrap.go at the configuration
// boundary: that file is the bootstrap wire, this is the stored field, and the
// field has a second consumer that is not bootstrap at all — ruling 31, "Boot
// enumeration reads `palace.profiles` plus the `standing` flag; no new config
// field". That second consumer is why `databases` is a flat list here: a boot
// enumeration wants the set of databases a standing profile covers, not a role
// routing.
//
// DIVERGENCE FROM THE QUARRY, recorded rather than reconciled: the ruled shape
// carries no role names, and internal/palace's ProfileRegistry is
// `map[string]ScopeProfile` over six NAMED roles
// (internal/palace/bootstrap_scope.go:47-54). A flat `databases: [string]`
// cannot fill six named roles without deriving the role from the database name,
// which is exactly the single-stem derivation r52 forbids and which
// palace-scoped-bootstrap.v1.md records as dropped. So this type is the stored
// authority value and the ruled shape verbatim; turning one into a routing is
// not attempted here and is reported to the prime as an open ruling rather than
// guessed. PalaceProfileRoleRoutingUnresolved is the cause a reader names when
// it is asked for a routing this shape does not carry.

// PalaceProfileMaxProfiles and PalaceProfileMaxDatabases bound the stored list
// so a malformed durable row cannot make every reader walk an unbounded slice.
// They are the same kind of bound as FaceConfig's family bound and exist for
// the same reason; neither is a registry.
const (
	PalaceProfileMaxProfiles  = 64
	PalaceProfileMaxDatabases = 16
)

// PalaceProfileRoleRoutingUnresolved is the cause token a consumer that needs a
// per-role routing reports when a profile carries only `databases`. It is a
// named refusal rather than an empty routing, because an empty routing reads on
// the wire as "this profile selects nothing", which is an unobserved state.
const PalaceProfileRoleRoutingUnresolved = "bootstrap_profile_role_routing_unresolved"

// PalaceProfile is one operator-declared Palace profile: its name, the
// catalogued databases it covers, and whether it is a standing profile the boot
// enumeration reads (ruling 31).
//
// Name is the identity: two profiles never share one, and the name is what a
// caller passes as `profile`. Databases names catalogued databases explicitly —
// nothing here enumerates the catalog, and no name is derived from another
// (r52). Standing is a flag on the profile, not a second field.
//
// Roles (Jeff's ruling 2026-10-16, Palace memory gormlin:47: "extend the
// bootstrap profile roles") is the optional six-role routing, using the
// bootstrap wire's own role shape. Each role is a whole catalogued database
// name or empty; nothing is derived from Databases or from another role. A
// profile with nil Roles keeps the PalaceProfileRoleRoutingUnresolved refusal.
type PalaceProfile struct {
	Name      string                `json:"name"`
	Databases []string              `json:"databases"`
	Standing  bool                  `json:"standing"`
	Roles     *PalaceBootstrapScope `json:"roles,omitempty"`
}

// ClonePalaceProfile detaches the Databases slice. A stored configuration value
// a consumer can reorder in place is a value two readers can disagree about.
func ClonePalaceProfile(profile PalaceProfile) PalaceProfile {
	profile.Databases = append(profile.Databases[:0:0], profile.Databases...)
	if profile.Roles != nil {
		roles := *profile.Roles
		profile.Roles = &roles
	}
	return profile
}

// ClonePalaceProfiles detaches a whole list, element by element.
func ClonePalaceProfiles(profiles []PalaceProfile) []PalaceProfile {
	if profiles == nil {
		return nil
	}
	out := make([]PalaceProfile, 0, len(profiles))
	for _, profile := range profiles {
		out = append(out, ClonePalaceProfile(profile))
	}
	return out
}

// PalaceProfilesChanged reports whether two stored selections differ in any
// field a consumer acts on, in order as well as by membership: the order is what
// a boot enumeration walks and what an Admin row lists.
func PalaceProfilesChanged(before, after []PalaceProfile) bool {
	if len(before) != len(after) {
		return true
	}
	for i := range before {
		if before[i].Name != after[i].Name || before[i].Standing != after[i].Standing ||
			len(before[i].Databases) != len(after[i].Databases) {
			return true
		}
		if (before[i].Roles == nil) != (after[i].Roles == nil) ||
			(before[i].Roles != nil && *before[i].Roles != *after[i].Roles) {
			return true
		}
		for j := range before[i].Databases {
			if before[i].Databases[j] != after[i].Databases[j] {
				return true
			}
		}
	}
	return false
}

// PalaceStandingProfiles is ruling 31's read: the profiles the boot enumeration
// walks, in stored order, without a second config field. It returns the
// profiles themselves rather than their database names flattened, because the
// enumeration reports per-profile provenance.
func PalaceStandingProfiles(profiles []PalaceProfile) []PalaceProfile {
	out := make([]PalaceProfile, 0, len(profiles))
	for _, profile := range profiles {
		if profile.Standing {
			out = append(out, ClonePalaceProfile(profile))
		}
	}
	return out
}
