package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type loggingConsumer struct {
	slot        *diag.FileSinkSlot
	diagnostics *diaghost.Service
}

func applyLoggingSink(log *slog.Logger, slot *diag.FileSinkSlot, diagnostics *diaghost.Service, snapshot config.Snapshot) error {
	cfg := snapshot.Config
	format := cfg.LoggingFormat
	if format == "" {
		format = "json"
	}
	path := cfg.LoggingFilePath
	if path == "" {
		path = filepath.Join(cfg.DataRoot, "logs", logFileName)
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(cfg.DataRoot, path)
	}
	path = filepath.Clean(path)
	_, _, observedFormat, observedPath, _ := slot.State()
	if observedFormat == format && observedPath == path {
		slot.NoteFailure(format, path, nil)
		publishLoggingState(slot, diagnostics, snapshot.Revision)
		return nil
	}
	if observedPath == path {
		if err := slot.ChangeFormat(format, path); err != nil {
			return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, err)
		}
		publishLoggingState(slot, diagnostics, snapshot.Revision)
		log.Info("diagnostic file format applied", "module", "config", "receipt", true,
			"revision", snapshot.Revision, "format", format, "path", path)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, fmt.Errorf("create log directory: %w", err))
	}
	prepared, err := diag.NewFormattedFileSink(path, format, fileSinkMaxBytes, fileSinkMaxFiles)
	if err != nil {
		return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, err)
	}
	if err := slot.Swap(prepared, format, path); err != nil {
		publishLoggingState(slot, diagnostics, snapshot.Revision)
		log.Error("diagnostic file sink swapped but previous sink close failed", "module", "config", "receipt", true,
			"revision", snapshot.Revision, "observed_format", format, "observed_path", path, "cause", err.Error())
		return err
	}
	publishLoggingState(slot, diagnostics, snapshot.Revision)
	log.Info("diagnostic file sink applied", "module", "config", "receipt", true,
		"revision", snapshot.Revision, "format", format, "path", path)
	return nil
}

func noteLoggingPreparationFailure(log *slog.Logger, slot *diag.FileSinkSlot, diagnostics *diaghost.Service,
	snapshot config.Snapshot, format, path string, err error) error {
	slot.NoteFailure(format, path, err)
	publishLoggingState(slot, diagnostics, snapshot.Revision)
	log.Error("diagnostic file sink preparation failed; previous sink remains active", "module", "config", "receipt", true,
		"revision", snapshot.Revision, "desired_format", format, "desired_path", path,
		"observed_format", stateObservedFormat(slot), "observed_path", stateObservedPath(slot), "error_type", fmt.Sprintf("%T", err), "cause", err.Error())
	return err
}

func publishLoggingState(slot *diag.FileSinkSlot, diagnostics *diaghost.Service, revision uint64) {
	desiredFormat, desiredPath, observedFormat, observedPath, cause := slot.State()
	diagnostics.SetLoggingState(seam.HostLoggingDiagnostics{DesiredFormat: desiredFormat, DesiredPath: desiredPath,
		ObservedFormat: observedFormat, ObservedPath: observedPath, ConsumerError: cause, ConfigurationRevision: revision})
}

func stateObservedFormat(slot *diag.FileSinkSlot) string {
	_, _, format, _, _ := slot.State()
	return format
}
func stateObservedPath(slot *diag.FileSinkSlot) string {
	_, _, _, path, _ := slot.State()
	return path
}
