package main

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/alerts"
	"os"
	"path/filepath"
)

// A protocol registration is global; the notification is the profile authority.
// A removed profile is refused rather than silently creating an empty replacement.
func notificationProfileFlags(flags cliFlags) (cliFlags, error) {
	if !alerts.IsActivationURI(flags.activationURI) {
		return flags, nil
	}
	activation, err := alerts.ParseActivation(flags.activationURI)
	if err != nil {
		return flags, err
	}
	if activation.ProfileRoot == "" {
		return flags, fmt.Errorf("notification has no originating profile; open its event from the original profile")
	}
	if !filepath.IsAbs(activation.ProfileRoot) {
		return flags, fmt.Errorf("notification profile path must be absolute")
	}
	info, err := os.Stat(activation.ProfileRoot)
	if err != nil {
		return flags, fmt.Errorf("notification profile is unavailable: %w", err)
	}
	if !info.IsDir() {
		return flags, fmt.Errorf("notification profile is not a directory")
	}
	if flags.adoptProfileFrom != "" {
		return flags, fmt.Errorf("notification activation cannot adopt a profile")
	}
	flags.dataRoot = filepath.Clean(activation.ProfileRoot)
	flags.dataRootFromProfile = false
	return flags, nil
}
