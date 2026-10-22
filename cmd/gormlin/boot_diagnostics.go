package main

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"log/slog"
	"strings"
)

// applyDebugSelection keeps the diag handler in step with live configuration
// edits (CLAUDE.md: debug selection is live-configurable without restart).
// Wave 1 has no edit surface yet; the subscription is the contract wiring.
func applyDebugSelection(log *slog.Logger, handler *diag.Handler, snapshot config.Snapshot) error {
	raw := strings.Join(snapshot.Config.DebugModules, ",")
	if len(snapshot.Config.DebugModules) == 0 {
		handler.SetModules(nil)
		log.Info("debug selection applied", "module", "config", "receipt", true, "revision", snapshot.Revision, "modules", []string{}, "count", 0, "source", snapshot.Source)
		return nil
	}
	mods, err := diag.ParseDebugFlag(raw, registryNames())
	if err != nil {
		log.Error("debug selection rejected", "module", "cli", "revision", snapshot.Revision,
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return err
	}
	handler.SetModules(mods)
	log.Info("debug selection applied", "module", "config", "receipt", true, "revision", snapshot.Revision, "modules", mods, "count", len(mods), "source", snapshot.Source)
	return nil
}

func applyLoggingLevel(log *slog.Logger, handler *diag.Handler, snapshot config.Snapshot) error {
	levels := map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}
	level, ok := levels[snapshot.Config.LoggingLevel]
	if !ok {
		return fmt.Errorf("unknown logging level %q", snapshot.Config.LoggingLevel)
	}
	handler.SetLevel(level)
	log.Info("diagnostic level applied", "module", "config", "receipt", true, "revision", snapshot.Revision, "level", snapshot.Config.LoggingLevel)
	return nil
}
