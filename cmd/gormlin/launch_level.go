package main

import "github.com/jeffpierce/gormlin/internal/diag"

// applyLaunchLevel makes --log-level take effect from the first boot line, not
// only once the configuration authority delivers it (config_live.go applies the
// same value to the stored setting, and the level consumer keeps it live).
// run() validated the name; a value that still fails to parse leaves the WARN
// default in place.
func applyLaunchLevel(handler *diag.Handler, flags cliFlags) {
	if !flags.logLevelSet {
		return
	}
	if level, err := diag.ParseLevel(flags.logLevel); err == nil {
		handler.SetLevel(level)
	}
}
