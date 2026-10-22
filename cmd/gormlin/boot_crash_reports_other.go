//go:build !darwin && !windows

package main

import (
	"log/slog"
	"time"
)

// reportPreviousCrashReports reads macOS DiagnosticReports and Windows Error
// Reporting; Linux keeps its crash evidence in the previous session's own log
// and crash-output.txt.
func reportPreviousCrashReports(*slog.Logger, time.Time, int) {}
