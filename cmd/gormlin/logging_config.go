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
	budget := effectiveLogRetentionBudget(cfg.LoggingRetentionBudgetBytes)
	_, _, observedFormat, observedPath, _ := slot.State()
	if observedFormat == format && observedPath == path {
		observedBudget, _ := slot.CurrentRetention()
		if observedBudget != budget {
			if err := slot.ChangeRetention(format, path, budget, diag.DefaultLogRetentionAge); err != nil {
				return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, err)
			}
			log.Info("diagnostic log retention applied", "module", "config", "receipt", true,
				"revision", snapshot.Revision, "retention_budget_bytes", budget, "retention_age_days", 14)
		}
		slot.NoteFailure(format, path, nil)
		publishLoggingState(slot, diagnostics, snapshot.Revision, budget)
		return nil
	}
	if observedPath == path {
		if err := slot.ChangeRetention(format, path, budget, diag.DefaultLogRetentionAge); err != nil {
			return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, err)
		}
		publishLoggingState(slot, diagnostics, snapshot.Revision, budget)
		log.Info("diagnostic file format and retention applied", "module", "config", "receipt", true,
			"revision", snapshot.Revision, "format", format, "path", path, "retention_budget_bytes", budget)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, fmt.Errorf("create log directory: %w", err))
	}
	prepared, err := diag.NewRetainedFileSink(path, format, diag.DefaultLogFileMaxBytes, budget, diag.DefaultLogRetentionAge)
	if err != nil {
		return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, err)
	}
	if err := slot.Swap(prepared, format, path); err != nil {
		publishLoggingState(slot, diagnostics, snapshot.Revision, budget)
		log.Error("diagnostic file sink swapped but previous sink close failed", "effect", "diagnostic_sink_state_uncertain", "module", "config", "receipt", true,
			"revision", snapshot.Revision, "observed_format", format, "observed_path", path, "cause", err.Error())
		return err
	}
	publishLoggingState(slot, diagnostics, snapshot.Revision, budget)
	log.Info("diagnostic file sink applied", "module", "config", "receipt", true,
		"revision", snapshot.Revision, "format", format, "path", path)
	return nil
}

func noteLoggingPreparationFailure(log *slog.Logger, slot *diag.FileSinkSlot, diagnostics *diaghost.Service,
	snapshot config.Snapshot, format, path string, err error) error {
	slot.NoteFailure(format, path, err)
	publishLoggingState(slot, diagnostics, snapshot.Revision, effectiveLogRetentionBudget(snapshot.Config.LoggingRetentionBudgetBytes))
	log.Error("diagnostic file sink preparation failed; previous sink remains active", "effect", "previous_log_sink_stays_in_use", "module", "config", "receipt", true,
		"revision", snapshot.Revision, "desired_format", format, "desired_path", path,
		"observed_format", stateObservedFormat(slot), "observed_path", stateObservedPath(slot), "error_type", fmt.Sprintf("%T", err), "cause", err.Error())
	return err
}

func effectiveLogRetentionBudget(budget int64) int64 {
	if budget > 0 {
		return budget
	}
	return diag.DefaultLogRetentionBudgetBytes
}

func publishLoggingState(slot *diag.FileSinkSlot, diagnostics *diaghost.Service, revision uint64, desiredBudget int64) {
	desiredFormat, desiredPath, observedFormat, observedPath, cause := slot.State()
	observedBudget, maxAge := slot.CurrentRetention()
	state := seam.HostLoggingDiagnostics{DesiredFormat: desiredFormat, DesiredPath: desiredPath,
		DesiredRetentionBudgetBytes: desiredBudget, ObservedFormat: observedFormat, ObservedPath: observedPath,
		ObservedRetentionBudgetBytes: observedBudget, ConsumerError: cause, RuntimeError: slot.RuntimeError(), ConfigurationRevision: revision}
	if info, err := diag.InspectRetention(observedPath, observedBudget, maxAge); err != nil {
		state.RetentionError = err.Error()
	} else {
		state.RetainedCompressedBytes = info.CompressedBytes
		state.RetentionKeepingSeconds = int64(info.Keeping.Seconds())
	}
	diagnostics.SetLoggingState(state)
}

func stateObservedFormat(slot *diag.FileSinkSlot) string {
	_, _, format, _, _ := slot.State()
	return format
}
func stateObservedPath(slot *diag.FileSinkSlot) string {
	_, _, _, path, _ := slot.State()
	return path
}
