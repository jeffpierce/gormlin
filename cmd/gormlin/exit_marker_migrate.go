package main

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	goalstore "github.com/jeffpierce/gormlin/internal/goals"
)

// The first boot of a build that writes the exit marker finds no marker: the
// previous session was an older build. Without an answer the goal sweep would
// apply the crash rule and cut every goal left running by an ordinary restart
// into this build. So, once, when the marker is missing, the boot falls back to
// the log scan the older builds used to learn how that session ended. Every
// later boot has a marker and never reads the log on the boot path.

// bootPreviousExit is the boot's answer for the goal sweep: the exit marker,
// or the one-time legacy log scan when this owner has no marker yet.
func bootPreviousExit(log *slog.Logger, logsDir, logPath string, cutoff previousCutoff, sessionID string, owner, crashReported bool) goalstore.PreviousExit {
	missing := owner && exitMarkerAbsent(logsDir)
	exit := beginExitMarker(log, logsDir, sessionID, owner, crashReported)
	if missing {
		exit = legacyPreviousExit(log, logPath, cutoff, sessionID, crashReported)
	}
	return exit
}

// exitMarkerAbsent reports whether this owner's marker file does not exist yet.
func exitMarkerAbsent(logsDir string) bool {
	_, err := os.Stat(filepath.Join(logsDir, exitMarkerName))
	return errors.Is(err, os.ErrNotExist)
}

// legacyPreviousExit is the pre-marker decision: the newest earlier window
// session in the log tail, judged by its shutdown/restart receipts.
func legacyPreviousExit(log *slog.Logger, logPath string, cutoff previousCutoff, sessionID string, crashReported bool) goalstore.PreviousExit {
	started := time.Now()
	data, err := diag.ReadPreviousTail(logPath, diag.PreviousLogReadLimit)
	if err != nil {
		log.Warn("previous exit fallback unreadable", "module", "cli", "receipt", true, "path", logPath, "cause", err.Error(),
			"effect", "goal_sweep_treats_previous_session_as_unknown_crash_rule_applies")
		return goalstore.PreviousExit{}
	}
	sessions := diag.ScanPreviousSessionBytes(data, cutoff.at, sessionID)
	exit := goalstore.PreviousExit{}
	if w := sessions.Window; w != nil {
		exit = goalstore.PreviousExit{Known: true, Clean: w.CleanExit && !crashReported, RestartRequested: w.RestartRequested, SessionID: w.SessionID}
	}
	log.Info("previous exit read from log (marker missing, first boot of a marker build)", "module", "cli", "receipt", true,
		"decision", "legacy_log_scan", "known", exit.Known, "clean", exit.Clean, "restart_requested", exit.RestartRequested,
		"previous_session_id", exit.SessionID, "tail_bytes", len(data), "elapsed_ms", time.Since(started).Milliseconds())
	return exit
}
