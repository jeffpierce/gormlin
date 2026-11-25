package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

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
	maxAge := effectiveLogRetentionAge(cfg.LoggingRetentionDays)
	_, _, observedFormat, observedPath, consumerError := slot.State()
	observedBudget, observedAge := slot.CurrentRetention()
	if observedFormat == format && observedPath == path {
		if observedBudget != budget || observedAge != maxAge || consumerError != "" || slot.RuntimeError() != "" {
			// Applied on the sink's writer before this returns: segments older
			// than the new age are removed now, not at the next rotation.
			if err := slot.ChangeRetention(format, path, budget, maxAge); err != nil {
				return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, err)
			}
			log.Info("diagnostic log retention applied", "module", "config", "receipt", true, "revision", snapshot.Revision,
				"retention_budget_bytes", budget, "previous_retention_budget_bytes", observedBudget,
				"retention_age_days", ageDays(maxAge), "previous_retention_age_days", ageDays(observedAge))
		}
		slot.NoteFailure(format, path, nil)
		publishLoggingState(slot, diagnostics, snapshot.Revision, budget)
		return nil
	}
	if observedPath == path {
		if err := slot.ChangeRetention(format, path, budget, maxAge); err != nil {
			return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, err)
		}
		publishLoggingState(slot, diagnostics, snapshot.Revision, budget)
		log.Info("diagnostic file format and retention applied", "module", "config", "receipt", true,
			"revision", snapshot.Revision, "format", format, "path", path, "retention_budget_bytes", budget,
			"retention_age_days", ageDays(maxAge), "previous_retention_age_days", ageDays(observedAge))
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return noteLoggingPreparationFailure(log, slot, diagnostics, snapshot, format, path, fmt.Errorf("create log directory: %w", err))
	}
	prepared, err := diag.NewRetainedFileSink(path, format, diag.DefaultLogFileMaxBytes, budget, maxAge)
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
		"revision", snapshot.Revision, "format", format, "path", path, "retention_age_days", ageDays(maxAge))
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

// effectiveLogRetentionAge turns the saved LoggingRetentionDays into the sink's
// age limit; zero (a snapshot from before the setting existed) is the default.
func effectiveLogRetentionAge(days int) time.Duration {
	if days > 0 {
		return time.Duration(days) * 24 * time.Hour
	}
	return diag.DefaultLogRetentionAge
}

func ageDays(age time.Duration) int64 { return int64(age / (24 * time.Hour)) }

func publishLoggingState(slot *diag.FileSinkSlot, diagnostics *diaghost.Service, revision uint64, desiredBudget int64) {
	read := func() seam.HostLoggingDiagnostics {
		observed := slot.Observe()
		return seam.HostLoggingDiagnostics{DesiredFormat: observed.DesiredFormat, DesiredPath: observed.DesiredPath,
			DesiredRetentionBudgetBytes: desiredBudget, ObservedFormat: observed.Format, ObservedPath: observed.Path,
			ObservedRetentionBudgetBytes: observed.Budget, ObservedRetentionAgeDays: ageDays(observed.MaxAge), ConsumerError: observed.ConsumerError,
			RuntimeError: observed.RuntimeError, EvidenceLoss: observed.EvidenceLoss, ConfigurationRevision: revision}
	}
	diagnostics.SetLoggingSource(read(), read)
}

func stateObservedFormat(slot *diag.FileSinkSlot) string {
	_, _, format, _, _ := slot.State()
	return format
}
func stateObservedPath(slot *diag.FileSinkSlot) string {
	_, _, _, path, _ := slot.State()
	return path
}
