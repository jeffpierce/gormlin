package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/homes"
)

const (
	// stderrFlushTimeout bounds the final stderr flush at exit. If the parent
	// stopped reading the pipe (a past shutdown hang's cause), the flush cannot
	// complete and the process exits anyway; the file log already carries
	// the stderr_dropped count from the shutdown-diag receipt.
	stderrFlushTimeout = 2 * time.Second
	homesDrainTimeout  = 2 * time.Second
	usageHeldTimeout   = 3 * time.Second // the last write of usage lines still held in memory
)

// shutdown releases resources in reverse construction order with a receipt
// per step. The diag receipt is written before the file sink closes so the
// rotating log carries the chain — including how many stderr lines the
// bounded stderr sink had to drop; the stderr sink survives to the end and
// is flushed within stderrFlushTimeout. A homes or file-sink close error is
// a failure exit, not a shrug; a stderr flush timeout is not, because the
// only thing it proves is that nobody is reading stderr any more.
func shutdown(log *slog.Logger, l *homes.Homes, fileSink *diag.FileSinkSlot, stderrSink *diag.AsyncSink, afterHomesClose ...func()) int {
	code := exitOK
	pending := closeBootHomes(log, l)
	if len(pending) > 0 {
		code = exitFailure
		noteShutdownIncomplete(pending) // the jobs authority or a usage write did not end: not a clean end
	}
	recordExitClean("shutdown", false) // the last step of the shutdown: clean, or shutdown_incomplete when a wait ran out
	log.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "shutdown-diag",
		"dropped", fileSink.Dropped(), "stderr_dropped", stderrSink.Dropped())
	// The exit receipt is the file log's last line, so it is written before the file closes (written after, it
	// reached only stderr, which a GUI launch does not have). A close failure after it is reported on stderr.
	log.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "exit", "code", code)
	if err := fileSink.Close(); err != nil {
		log.Error("shutdown failed", "effect", "diagnostic_log_may_be_missing_its_tail", "module", "cli", "receipt", true, "stage", "shutdown-diag",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error(), "exit_code", exitFailure)
		code = exitFailure
	}
	// Ownership lasts through the final diagnostic write/flush.
	if len(pending) == 0 {
		for _, closeOwner := range afterHomesClose {
			closeOwner()
		}
	}
	// Best effort: the file is closed, so a timeout here has no sink left to
	// report to; the stderr_dropped count above is the durable evidence.
	_ = stderrSink.CloseWithin(stderrFlushTimeout)
	return code
}

// failBoot names the typed cause on the active diag sinks, releases whatever
// was already constructed in reverse order, and returns the failure code.
// ctx is boot's context: a stage that returned only its cancellation after a
// quit signal or an application quit is a clean exit with no alert.
// The ambiguous window stage is left to the window lifecycle owner, which can
// distinguish a creation failure from an ordinary failure after a surface ran.
func failBoot(ctx context.Context, log *slog.Logger, stage string, err error, l *homes.Homes, fileSink *diag.FileSinkSlot, stderrSink *diag.AsyncSink, flags cliFlags, afterHomesClose ...func()) int {
	code := exitFailure
	outcome := "boot_failed"
	releaseBootHold(log, nil, true, "boot ended before the configured level was read") // boot_hold.go
	if bootCancellationOnly(err) && ctx.Err() != nil {
		code, outcome = exitOK, "boot_cancelled"
		log.Info("boot cancelled", "module", "cli", "receipt", true, "stage", stage,
			"reason", "application-exit-requested")
		recordExitClean("boot_cancelled", false)
	} else {
		log.Error("boot failed", "effect", "gormlin_did_not_start", "module", "cli", "receipt", true, "stage", stage,
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		recordExitClean("boot_failed", false) // an orderly end, as the log scan has always read it
	}
	alert := "not_shown"
	alertStarted := time.Now()
	if code != exitOK && flags.interactiveBoot() && stage != "window" && stage != "headless" && ctx.Err() == nil && !errors.Is(err, errTakeoverHandled) {
		logPath := ""
		if fileSink != nil {
			_, _, _, logPath, _ = fileSink.State()
		}
		alert = showBootAlert(log, stage, err, logPath, nil)
	}
	alertWaitMs := time.Since(alertStarted).Milliseconds()
	pending := closeBootHomes(log, l)
	if len(pending) > 0 {
		code = exitFailure
	}
	// The last line the file log gets: the process is about to return this
	// code. "shutdown receipt" is crash evidence, so it is written at WARN too.
	log.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "exit", "code", code,
		"boot_stage", stage, "outcome", outcome, "error_type", fmt.Sprintf("%T", err), "cause", safeAlertCause(err),
		"alert", alert, "alert_wait_ms", alertWaitMs)
	if fileSink != nil {
		if closeErr := fileSink.Close(); closeErr != nil {
			code = exitFailure
		}
	}
	if len(pending) == 0 {
		for _, closeOwner := range afterHomesClose {
			closeOwner()
		}
	}
	if stderrSink != nil {
		// The typed cause above is queued on stderr; give a live reader the
		// chance to see it, but never let a dead one hold the exit.
		_ = stderrSink.CloseWithin(stderrFlushTimeout)
	}
	return code
}

// closeBootHomes returns the stages that did not end in time. While there are
// any, the profile stays with this process until it exits.
func closeBootHomes(log *slog.Logger, l *homes.Homes) (pending []string) {
	if l == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), homesDrainTimeout)
	defer cancel()
	if err := l.CloseWithin(ctx); err != nil {
		log.Error("jobs authority did not drain", "module", "jobs", "receipt", true, "stage", "homes-close", "error", err.Error(), "effect", "profile ownership retained until process exit")
		pending = append(pending, "homes-close")
	} else {
		log.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "homes-close")
	}
	// This runs whether or not the homes drained. It is after the last usage
	// writer: the window has returned, and its teardown stopped the
	// turns, the billing poll and the bridge that takes operator charges, and
	// CloseWithin has just waited for the homes' background work. Only a writer
	// whose own shutdown wait ran out, which the log already names, can come
	// later, and the usage log refuses it. The log file is still open.
	if !writeHeldUsage(log, l) {
		pending = append(pending, "usage-held-lines")
	}
	return pending
}

// writeHeldUsage gives usage lines their month file refused one last write, and
// says how many it saved. usagelog names each line it could not. false: a usage
// write is still running, and it could overwrite what a new owner of the profile
// writes to the same month file, so the profile is not released.
func writeHeldUsage(log *slog.Logger, l *homes.Homes) bool {
	count, err := l.Usage.WriteHeldAtExit(usageHeldTimeout)
	if err != nil {
		l.HoldProfile()
		log.Error("a usage write did not end at exit", "module", "cli", "receipt", true, "stage", "usage-held-lines",
			"written", count.Written, "lost", count.Lost, "unconfirmed", count.Unconfirmed, "error", err.Error(),
			"effect", "profile ownership retained until process exit; usage lines still held in memory, if any, are lost")
		return false
	}
	log.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "usage-held-lines",
		"written", count.Written, "lost", count.Lost, "unconfirmed", count.Unconfirmed)
	return true
}

func mayReleaseProfile(h *homes.Homes) bool {
	return h == nil || h.ProfileReleaseAllowed()
}

// Expected cancellation must not conceal a cleanup failure joined to it.
func bootCancellationOnly(err error) bool {
	if err == context.Canceled {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !bootCancellationOnly(cause) {
				return false
			}
		}
		return true
	}
	if cause := errors.Unwrap(err); cause != nil {
		return bootCancellationOnly(cause)
	}
	return false
}
