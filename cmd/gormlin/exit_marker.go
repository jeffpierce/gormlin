package main

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	goalstore "github.com/jeffpierce/gormlin/internal/goals"
)

// The exit marker is how a boot learns, without reading any log, whether the
// previous window session ended on purpose. The goal sweep needs exactly that
// (goalstore.PreviousExit); everything else a boot used to dig out of the old
// log tail is diagnostics and runs after the window is up
// (boot_previous_background.go).
//
// The window owner writes <data root>/logs/last-exit.json as state=running as
// soon as it holds the window instance. A restart request and the start of the
// window shutdown rewrite it state=shutting_down: the end was asked for, nothing
// more. Only the very last step of the shutdown (boot_shutdown.go, after the
// homes closed) writes state=clean; a shutdown whose waits ran out of budget
// writes state=shutdown_incomplete with the names of what was still pending.
// A declined restart writes running again. A boot that holds the instance lock
// and finds anything but clean knows the previous session did not finish ending:
// it died or was killed (running, shutting_down) or was left with unsettled work
// (shutdown_incomplete).
const exitMarkerName = "last-exit.json"

const (
	exitStateRunning      = "running"
	exitStateShuttingDown = "shutting_down"
	exitStateClean        = "clean"
	exitStateIncomplete   = "shutdown_incomplete"
)

type exitMarker struct {
	SessionID        string    `json:"session_id"`
	PID              int       `json:"pid"`
	State            string    `json:"state"`
	RestartRequested bool      `json:"restart_requested"`
	EndedBy          string    `json:"ended_by,omitempty"` // shutdown, boot_failed, boot_cancelled, restart_requested
	Pending          []string  `json:"pending,omitempty"`  // shutdown_incomplete: the waits that ran out of budget
	At               time.Time `json:"at"`
}

// exitMarkerWriter is the one live marker of this process. Its mutex orders the
// restart-request goroutine against the shutdown path; after the final clean
// write nothing may flip the file back to running.
type exitMarkerWriter struct {
	path      string
	sessionID string
	pid       int
	log       *slog.Logger
	mu        sync.Mutex
	restart   bool
	finished  bool
	pending   []string // waits that ran out of budget; turns the final write into shutdown_incomplete
}

// activeExitMarker is nil unless this process is the window owner; every
// record* helper is then a no-op, so headless and failed-before-claim runs
// never touch the previous session's marker.
var activeExitMarker atomic.Pointer[exitMarkerWriter]

// readExitMarker returns the marker or the real cause it cannot be used.
func readExitMarker(path string) (exitMarker, error) {
	var m exitMarker
	raw, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return exitMarker{}, err
	}
	return m, nil
}

// previousExitFromMarker is the decision: how did the previous window session
// end? A marker we cannot use leaves Known=false, which the goal sweep treats
// as a crash exactly as it does when no earlier session is found. cause names
// the branch for the boot receipt.
func previousExitFromMarker(m exitMarker, readErr error, crashReported bool) (goalstore.PreviousExit, string) {
	switch {
	case errors.Is(readErr, os.ErrNotExist):
		return goalstore.PreviousExit{}, "marker_missing"
	case readErr != nil:
		return goalstore.PreviousExit{}, "marker_unreadable"
	case m.State == exitStateClean:
		return goalstore.PreviousExit{Known: true, Clean: !crashReported, RestartRequested: m.RestartRequested, SessionID: m.SessionID}, "marker_clean"
	case m.State == exitStateRunning:
		return goalstore.PreviousExit{Known: true, Clean: false, SessionID: m.SessionID}, "marker_running_previous_session_died"
	case m.State == exitStateShuttingDown:
		// The end was asked for and never finished: the process was killed or
		// died inside its shutdown. Not clean, whatever the quit asked for.
		return goalstore.PreviousExit{Known: true, Clean: false, RestartRequested: m.RestartRequested, SessionID: m.SessionID}, "marker_shutting_down_never_finished"
	case m.State == exitStateIncomplete:
		return goalstore.PreviousExit{Known: true, Clean: false, RestartRequested: m.RestartRequested, SessionID: m.SessionID}, "marker_shutdown_incomplete"
	default:
		return goalstore.PreviousExit{}, "marker_state_unknown"
	}
}

// beginExitMarker runs once, for the window owner, after the log writer and the
// crash-output harvest. It reads the previous marker, logs the decision, then
// claims the file for this session. Non-owners return Known=false and write
// nothing.
func beginExitMarker(log *slog.Logger, logsDir, sessionID string, owner, crashReported bool) goalstore.PreviousExit {
	if !owner {
		log.Info("previous exit marker skipped", "module", "cli", "receipt", true, "reason", "not_window_recovery_owner")
		return goalstore.PreviousExit{}
	}
	path := filepath.Join(logsDir, exitMarkerName)
	started := time.Now()
	prev, readErr := readExitMarker(path)
	exit, cause := previousExitFromMarker(prev, readErr, crashReported)
	if readErr != nil {
		// Missing is expected once (first launch, or the first launch of a
		// build that writes the marker); anything else is a damaged file.
		log.Warn("previous exit marker unusable", "module", "cli", "receipt", true, "path", path, "cause", cause,
			"error", readErr.Error(), "effect", "goal_sweep_treats_previous_session_as_unknown_crash_rule_applies")
	}
	log.Info("previous exit marker read", "module", "cli", "receipt", true, "decision", cause,
		"previous_session_id", prev.SessionID, "previous_pid", prev.PID, "previous_state", prev.State,
		"previous_ended_by", prev.EndedBy, "previous_pending", prev.Pending, "previous_restart_requested", prev.RestartRequested,
		"previous_marker_at", evidenceStamp(prev.At), "known", exit.Known, "clean", exit.Clean,
		"crash_output_reported", crashReported, "read_ms", time.Since(started).Milliseconds())
	w := &exitMarkerWriter{path: path, sessionID: sessionID, pid: os.Getpid(), log: log}
	w.write(exitStateRunning, "")
	activeExitMarker.Store(w)
	return exit
}

// recordExitShuttingDown is an accepted restart request or the start of the
// window shutdown: the end was asked for, not reached. A boot that finds this
// state knows the shutdown never finished. A restart request that is still
// standing keeps restart_requested through the later writes.
func recordExitShuttingDown(endedBy string, restartRequested bool) {
	w := activeExitMarker.Load()
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return
	}
	if restartRequested {
		w.restart = true
	}
	if w.restart {
		endedBy = "restart_requested"
	}
	w.writeLocked(exitStateShuttingDown, endedBy)
}

// noteShutdownIncomplete records the waits that ran out of budget, so the final
// write says shutdown_incomplete instead of clean.
func noteShutdownIncomplete(pending []string) {
	w := activeExitMarker.Load()
	if w == nil || len(pending) == 0 {
		return
	}
	w.mu.Lock()
	w.pending = append(w.pending, pending...)
	w.mu.Unlock()
}

// recordExitClean is the orderly end: boot's shutdown (the last step of it) and
// failBoot. It writes clean unless noteShutdownIncomplete said a wait ran out of
// budget; then it writes shutdown_incomplete with the pending names.
func recordExitClean(endedBy string, restartRequested bool) {
	w := activeExitMarker.Load()
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return
	}
	if restartRequested {
		w.restart = true
	}
	w.finished = true
	if len(w.pending) > 0 {
		w.writeLocked(exitStateIncomplete, endedBy)
		return
	}
	w.writeLocked(exitStateClean, endedBy)
}

// recordExitRunning undoes a restart request the window declined (Stay), so a
// later crash is not mistaken for the restart that never happened.
func recordExitRunning() {
	w := activeExitMarker.Load()
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return
	}
	w.restart = false
	w.writeLocked(exitStateRunning, "")
}

func (w *exitMarkerWriter) write(state, endedBy string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writeLocked(state, endedBy)
}

// writeLocked replaces the marker atomically (temp file, flush, rename). A
// failure is a WARN with its cause: the next boot then reads a stale or missing
// marker and says so, rather than guessing silently.
func (w *exitMarkerWriter) writeLocked(state, endedBy string) {
	started := time.Now()
	raw, err := json.Marshal(exitMarker{SessionID: w.sessionID, PID: w.pid, State: state,
		RestartRequested: w.restart && state != exitStateRunning, EndedBy: endedBy, Pending: w.pendingFor(state), At: started.UTC()})
	if err == nil {
		err = replaceFileSynced(w.path, raw)
	}
	if err != nil {
		w.log.Warn("exit marker write failed", "module", "cli", "receipt", true, "path", w.path, "state", state,
			"ended_by", endedBy, "cause", err.Error(), "effect", "next_boot_cannot_tell_how_this_session_ended")
		return
	}
	w.log.Info("exit marker written", "module", "cli", "receipt", true, "path", w.path, "state", state,
		"ended_by", endedBy, "pending", w.pendingFor(state), "restart_requested", w.restart && state != exitStateRunning, "elapsed_ms", time.Since(started).Milliseconds())
}

func (w *exitMarkerWriter) pendingFor(state string) []string {
	if state == exitStateIncomplete {
		return w.pending
	}
	return nil
}

func replaceFileSynced(path string, raw []byte) error {
	tmp := path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(raw)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
