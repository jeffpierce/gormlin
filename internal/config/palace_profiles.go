package config

// palace_profiles.go — the `palace.profiles` configuration field: its default,
// its validation and its live-apply path.
//
// W-native; no quarry provenance header. The quarry's own row is
// `PalaceProfile{name, personal, shared, about, project, sessions, handoff}`
// (quarry internal/config/schema.go:479-487) read once at MCP face bring-up
// with no live edit and no revision ("Adding or renaming a profile requires a
// gormlin restart", quarry schema.go:455-457). Nothing is lifted: the shape
// differs by the prime's ruling and the field is live-editable here.
//
// Named split of internal/config/config.go and control.go at the field
// boundary, the same shape palace_tool_face.go and palace_similarity.go take,
// for CLAUDE.md's 300-line bound.
//
// Authority. contracts/catalog/palace-face-access.md §5 adds optional six-role
// routing to each profile while preserving the existing databases and standing
// fields. This file owns admissibility and whole-list replacement; the bootstrap
// reader consumes the exact optional role object.

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DefaultPalaceProfiles returns the ruled default: no profiles. It is an empty
// non-nil slice so a stored default and an operator-cleared list are the same
// value — "this install declares no profiles" — which is the state that makes a
// `profile` request a named refusal rather than a silent empty match
// (internal/palace/bootstrap_scope.go's ProfileRegistry.lookup).
func DefaultPalaceProfiles() []seam.PalaceProfile {
	return []seam.PalaceProfile{}
}

// palaceProfileMaxName matches the memory-database name discipline the rest of
// this authority applies: one short literal token, no control bytes.
const palaceProfileMaxName = 128

var palaceProfileRoleToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// validatePalaceProfiles admits or refuses one stored/edited list.
//
// Every check is an identity or explicitness rule, never a routing decision. A
// blank or padded name, a duplicate name, a blank or padded database name, a
// duplicate database within one profile, and a path separator in a database name
// are all refused, because each would make one stored profile resolve two ways
// or name a database the catalog cannot hold. The two bounds come from
// internal/seam's PalaceProfileMaxProfiles and PalaceProfileMaxDatabases.
//
// An EMPTY Databases list is admitted deliberately: a profile that declares no
// database yet is a real operator state (the profile exists, the databases are
// not created), and a consumer reports it as covering nothing rather than this
// authority refusing to store it.
func validatePalaceProfiles(profiles []seam.PalaceProfile) error {
	if len(profiles) > seam.PalaceProfileMaxProfiles {
		return fmt.Errorf("palace.profiles names %d profiles; at most %d are stored",
			len(profiles), seam.PalaceProfileMaxProfiles)
	}
	seen := make(map[string]struct{}, len(profiles))
	for _, profile := range profiles {
		if err := validatePalaceProfileName(profile.Name); err != nil {
			return err
		}
		if _, duplicate := seen[profile.Name]; duplicate {
			return fmt.Errorf("palace.profiles names profile %q twice", profile.Name)
		}
		seen[profile.Name] = struct{}{}
		if err := validatePalaceProfileDatabases(profile); err != nil {
			return err
		}
		if profile.Roles != nil {
			for _, role := range []struct{ name, database string }{
				{"personal", profile.Roles.Personal}, {"shared", profile.Roles.Shared}, {"about", profile.Roles.About},
				{"project", profile.Roles.Project}, {"sessions", profile.Roles.Sessions}, {"handoff", profile.Roles.Handoff},
			} {
				if role.database != "" && !palaceProfileRoleToken.MatchString(role.database) {
					return fmt.Errorf("palace.profiles profile %q role %q names %q, which is not a valid database token; use letters, digits, underscores and hyphens, starting with a letter or digit, 64 characters or fewer", profile.Name, role.name, role.database)
				}
			}
		}
	}
	return nil
}

func validatePalaceProfileName(name string) error {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name {
		return fmt.Errorf("palace.profiles contains a blank or padded profile name")
	}
	if len(name) > palaceProfileMaxName || strings.ContainsAny(name, "\r\n\x00") {
		return fmt.Errorf("palace.profiles profile name must be one short literal token")
	}
	return nil
}

func validatePalaceProfileDatabases(profile seam.PalaceProfile) error {
	if len(profile.Databases) > seam.PalaceProfileMaxDatabases {
		return fmt.Errorf("palace.profiles profile %q names %d databases; at most %d are stored",
			profile.Name, len(profile.Databases), seam.PalaceProfileMaxDatabases)
	}
	seen := make(map[string]struct{}, len(profile.Databases))
	for _, database := range profile.Databases {
		if strings.TrimSpace(database) == "" || strings.TrimSpace(database) != database {
			return fmt.Errorf("palace.profiles profile %q contains a blank or padded database name", profile.Name)
		}
		if strings.ContainsAny(database, `/\`+"\r\n\x00") {
			return fmt.Errorf("palace.profiles profile %q names database %q with a path separator", profile.Name, database)
		}
		if _, duplicate := seen[database]; duplicate {
			return fmt.Errorf("palace.profiles profile %q names database %q twice", profile.Name, database)
		}
		seen[database] = struct{}{}
	}
	return nil
}

// applyPalaceProfilesPatch is the whole apply: validate, then swap the list.
// There is no per-profile merge — the patch carries the complete list (see
// seam.ConfigPatch.PalaceProfiles), because a profile is identified by its name
// and a merge would make "remove this profile" unexpressible.
func applyPalaceProfilesPatch(c Config, profiles []seam.PalaceProfile) (Config, error) {
	if err := validatePalaceProfiles(profiles); err != nil {
		return Config{}, invalidPolicy(err.Error())
	}
	c.PalaceProfiles = seam.ClonePalaceProfiles(profiles)
	if c.PalaceProfiles == nil {
		c.PalaceProfiles = DefaultPalaceProfiles()
	}
	return c, nil
}
