package seam

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var palaceProfileRoleToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidatePalaceProfiles is the common admissibility boundary for new settings
// and native catalog writes. Database identities remain literal, not role tokens.
func ValidatePalaceProfiles(profiles []PalaceProfile) error {
	return validatePalaceProfiles(profiles, false)
}

// ValidateLegacyPalaceProfiles recognizes only the formerly accepted settings
// shape. It is for historical decoding, never permission to write a native list.
func ValidateLegacyPalaceProfiles(profiles []PalaceProfile) error {
	return validatePalaceProfiles(profiles, true)
}

func validatePalaceProfiles(profiles []PalaceProfile, legacy bool) error {
	if len(profiles) > PalaceProfileMaxProfiles {
		return fmt.Errorf("palace.profiles permits at most %d profiles", PalaceProfileMaxProfiles)
	}
	seen := make(map[string]bool, len(profiles))
	for i, profile := range profiles {
		if strings.TrimSpace(profile.Name) == "" || strings.TrimSpace(profile.Name) != profile.Name ||
			len(profile.Name) > 128 || invalidProfileControls(profile.Name, legacy) {
			return fmt.Errorf("palace.profiles entry %d has a blank, padded, oversized or control-bearing name", i+1)
		}
		if seen[profile.Name] {
			return fmt.Errorf("palace.profiles entry %d repeats a profile name", i+1)
		}
		seen[profile.Name] = true
		if len(profile.Databases) > PalaceProfileMaxDatabases {
			return fmt.Errorf("palace.profiles entry %d permits at most %d databases", i+1, PalaceProfileMaxDatabases)
		}
		databases := make(map[string]bool, len(profile.Databases))
		for j, database := range profile.Databases {
			if strings.TrimSpace(database) == "" || strings.TrimSpace(database) != database ||
				strings.ContainsAny(database, `/\`) || invalidProfileControls(database, legacy) ||
				(!legacy && strings.Contains(database, ":")) {
				return fmt.Errorf("palace.profiles entry %d database %d must be nonblank, unpadded and contain no separators, colon or controls", i+1, j+1)
			}
			if databases[database] {
				return fmt.Errorf("palace.profiles entry %d repeats database %d", i+1, j+1)
			}
			databases[database] = true
		}
		if profile.Roles == nil {
			continue
		}
		for _, role := range []string{profile.Roles.Personal, profile.Roles.Shared, profile.Roles.About,
			profile.Roles.Project, profile.Roles.Sessions, profile.Roles.Handoff} {
			if role != "" && !palaceProfileRoleToken.MatchString(role) {
				return fmt.Errorf("palace.profiles entry %d has an invalid role database token", i+1)
			}
		}
	}
	return nil
}

func invalidProfileControls(value string, legacy bool) bool {
	if legacy {
		return strings.ContainsAny(value, "\r\n\x00")
	}
	return strings.ContainsFunc(value, unicode.IsControl)
}
