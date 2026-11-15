package config

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Stored absence is migration input; a valid zero value is never absence.
func migrateStoredPresence(raw []byte, cfg *Config) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return configError(seam.CodeConfigInvalid, "snapshot_invalid", "The saved configuration must be an object.")
	}
	present := false
	for name, value := range fields {
		// encoding/json accepts the tagged name case-insensitively.
		if strings.EqualFold(name, "PalaceSimilarity") {
			present = true
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return configError(seam.CodeConfigInvalid, "invalid_similarity", "The saved Palace similarity policy must be an object, not null.")
			}
		}
	}
	if !present {
		cfg.PalaceSimilarity = DefaultPalaceSimilarity()
	}
	if seam.ValidatePalaceProfiles(cfg.PalaceProfiles) != nil && seam.ValidateLegacyPalaceProfiles(cfg.PalaceProfiles) == nil {
		cfg.palaceProfilesLegacyDigest = palaceProfilesDigest(cfg.PalaceProfiles)
	}
	return nil
}

func palaceProfilesDigest(profiles []seam.PalaceProfile) string {
	raw, err := json.Marshal(profiles)
	if err != nil {
		return ""
	}
	return digestBytes(raw)
}

func (c Config) validateStoredPalaceProfiles() error {
	err := validatePalaceProfiles(c.PalaceProfiles)
	if err != nil && c.palaceProfilesLegacyDigest != "" &&
		c.palaceProfilesLegacyDigest == palaceProfilesDigest(c.PalaceProfiles) &&
		seam.ValidateLegacyPalaceProfiles(c.PalaceProfiles) == nil {
		return nil
	}
	return err
}
