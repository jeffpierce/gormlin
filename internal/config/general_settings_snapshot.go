package config

import "github.com/jeffpierce/gormlin/internal/seam"

// GeneralSettingsForSnapshot applies the canonical public settings projection
// to one already-qualified immutable configuration snapshot.
func GeneralSettingsForSnapshot(snapshot Config) seam.GeneralSettings {
	return generalSettings(snapshot)
}
