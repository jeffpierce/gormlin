package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// cefLogRetained is how many previous cef.log files survive (cef.log.1..3).
const cefLogRetained = 3

// rotateCEFLog runs before CEF starts. CEF rewrites log_file on every launch,
// which erased the only CEF-side evidence of a crashed previous process.
func rotateCEFLog(log *slog.Logger, path string) {
	rotated, err := diag.RotateAtBoot(path, cefLogRetained)
	if err != nil {
		log.Warn("cef log rotation failed", "module", "browser", "receipt", true, "path", path,
			"cause", err.Error(), "effect", "previous_cef_log_will_be_overwritten")
		return
	}
	preserved := "none"
	if rotated {
		preserved = path + ".1"
	}
	log.Info("cef log rotation", "module", "browser", "receipt", true, "path", path,
		"previous_preserved_as", preserved, "retained", cefLogRetained)
}
