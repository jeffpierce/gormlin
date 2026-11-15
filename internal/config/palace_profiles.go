package config

import "github.com/jeffpierce/gormlin/internal/seam"

// DefaultPalaceProfiles is an explicit empty registry. Missing profiles never
// imply database enumeration or derived role names.
func DefaultPalaceProfiles() []seam.PalaceProfile { return []seam.PalaceProfile{} }

// File input and live patches share the native catalog's admissibility rules.
func validatePalaceProfiles(profiles []seam.PalaceProfile) error {
	return seam.ValidatePalaceProfiles(profiles)
}

// Replacement is whole-list: profile name is identity, not a merge hint.
func applyPalaceProfilesPatch(c Config, profiles []seam.PalaceProfile) (Config, error) {
	if err := validatePalaceProfiles(profiles); err != nil {
		return Config{}, invalidPolicy(err.Error())
	}
	c.PalaceProfiles = seam.ClonePalaceProfiles(profiles)
	c.palaceProfilesLegacyDigest = ""
	if c.PalaceProfiles == nil {
		c.PalaceProfiles = DefaultPalaceProfiles()
	}
	return c, nil
}
