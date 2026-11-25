package main

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"log/slog"
	"strings"
	"sync"
)

// applyDebugSelection keeps the diag handler in step with live configuration
// edits (debug selection is live-configurable without restart).
// Admin, Diagnostics, Debug modules and a watched gormlin.json edit the
// selection; this is where either takes effect.
func applyDebugSelection(log *slog.Logger, handler *diag.Handler, snapshot config.Snapshot, last *lastApplied) error {
	raw := strings.Join(snapshot.Config.DebugModules, ",")
	if len(snapshot.Config.DebugModules) == 0 {
		handler.SetModules(nil)
		if !last.changed(raw) {
			return nil
		}
		log.Info("debug selection applied", "module", "config", "receipt", true, "revision", snapshot.Revision, "modules", []string{}, "count", 0, "source", snapshot.Source)
		return nil
	}
	mods, err := diag.ParseDebugFlag(raw, registryNames())
	if err != nil {
		log.Error("debug selection rejected", "effect", "requested_debug_modules_not_enabled", "module", "cli", "revision", snapshot.Revision,
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return err
	}
	handler.SetModules(mods)
	if !last.changed(raw) {
		return nil
	}
	log.Info("debug selection applied", "module", "config", "receipt", true, "revision", snapshot.Revision, "modules", mods, "count", len(mods), "source", snapshot.Source)
	return nil
}

// lastApplied remembers the value a consumer last applied, so a revision that
// leaves it unchanged (any other config edit) is not logged as a change.
type lastApplied struct {
	mu   sync.Mutex
	seen bool
	key  string
}

func (l *lastApplied) changed(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen && l.key == key {
		return false
	}
	l.seen, l.key = true, key
	return true
}

func applyLoggingLevel(log *slog.Logger, handler *diag.Handler, snapshot config.Snapshot, last *lastApplied) error {
	level, err := diag.ParseLevel(snapshot.Config.LoggingLevel)
	if err != nil {
		log.Error("diagnostic level rejected", "module", "config", "revision", snapshot.Revision, "level", snapshot.Config.LoggingLevel, "effect", "level unchanged", "cause", err.Error())
		releaseBootHold(log, handler, false, "configured level rejected; held boot records judged at the launch level")
		return err
	}
	handler.SetLevel(level)
	releaseBootHold(log, handler, false, "configured level applied") // boot_hold.go
	if !last.changed(snapshot.Config.LoggingLevel) {
		return nil
	}
	log.Info("diagnostic level applied", "module", "config", "receipt", true, "revision", snapshot.Revision, "level", snapshot.Config.LoggingLevel, "verbose", handler.Verbose(), "source", snapshot.Source)
	return nil
}
