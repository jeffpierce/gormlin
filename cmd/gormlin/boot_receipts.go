package main

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// logSinkReceipts writes the receipts that open the log file's session and arms
// the process-level diagnostics (goroutine dump, CPU and heap profiles, runtime receipts, crash output). It
// returns true when the crash-output harvest reported a previous Go runtime
// crash. Moved out of boot() to keep that file under the house line limit.
func logSinkReceipts(log *slog.Logger, flags cliFlags, profile bootProfile, dataRoot string, sources []config.Source,
	instance *singleinstance.Holder, logsDir, sessionID string) bool {
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "diag-sinks",
		"stderr", true, "file", filepath.Join(logsDir, logFileName),
		"data_root_source", effectiveDataRootSource(sources),
		"max_bytes", int64(diag.DefaultLogFileMaxBytes), "retention_budget_bytes", diag.DefaultLogRetentionBudgetBytes,
		// Nothing is aged out until the saved Keep logs for (days) is read: the
		// "diagnostic log retention applied" receipt names the age in force.
		"retention_age_days", ageDays(diag.MaxLogRetentionAge), "retention_age_source", "until_saved_setting_applies",
		"queue_capacity", diag.DefaultFileSinkQueueCapacity,
		// The next boot's previous-session scan reads these two: pid tells the
		// main process's crash report from a CEF helper's, window_owner tells a
		// session this profile's instance lock proves dead from a headless one.
		"pid", os.Getpid(), "window_owner", instance.Primary() && !flags.noWindow, "writer_owner", instance.Primary())
	log.Info("data ownership selected", "module", "singleinstance", "receipt", true,
		"bootstrap_root", profile.root, "data_root", dataRoot, "root_key", instance.Names().Key, "link_profile_source", flags.linkProfileSource)
	for _, source := range sources {
		log.Info("configuration field", "module", "config", "field", source.Field, "value", source.Value, "source", source.From)
	}
	reportProfileAdoption(log, profile)
	reportStaleInstanceSocket(log, instance)
	reportLaunchConsole(log)
	reportAppIdentity(log)
	armGoroutineDump(log, logsDir, flags.dumpGoroutinesAfterSeconds)
	armCPUProfile(log, logsDir, flags.cpuProfileSet, flags.cpuProfileAfterSeconds, flags.cpuProfileSeconds)
	armHeapProfiles(log, logsDir, flags.heapProfileSeconds)
	threshold, cpuThreshold := flags.heapProfileThresholdMiB, flags.cpuProfileThresholdCores
	if !instance.Primary() {
		threshold, cpuThreshold = 0, 0
	}
	armRuntimeReceipts(log, logsDir, threshold, cpuThreshold)
	return armCrashOutput(log, logsDir, sessionID, instance.Primary() && !flags.noWindow)
}
