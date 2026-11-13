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
	for _, closeOwner := range afterHomesClose {
		closeOwner()
	}
	log.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "shutdown-diag",
		"dropped", fileSink.Dropped(), "stderr_dropped", stderrSink.Dropped())
	if err := fileSink.Close(); err != nil {
		log.Error("shutdown failed", "effect", "diagnostic_log_may_be_missing_its_tail", "module", "cli", "receipt", true, "stage", "shutdown-diag",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		code = exitFailure
	}
	if code == exitOK {
		log.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "exit", "code", 0)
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
	if bootCancellationOnly(err) && ctx.Err() != nil {
		code = exitOK
		log.Info("boot cancelled", "module", "cli", "receipt", true, "stage", stage,
			"reason", "application-exit-requested")
	} else {
		log.Error("boot failed", "effect", "gormlin_did_not_start", "module", "cli", "receipt", true, "stage", stage,
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
	}
	for _, closeOwner := range afterHomesClose {
		closeOwner()
	}
	if code != exitOK && !flags.noWindow && !flags.dumpTranscript && stage != "window" && stage != "headless" && ctx.Err() == nil {
		root, _ := launchRoot(flags) // an unresolved root leaves the Log line out
		showBootAlert(log, stage, err, root, nil)
	}
	if fileSink != nil {
		if closeErr := fileSink.Close(); closeErr != nil {
			code = exitFailure
		}
	}
	if stderrSink != nil {
		// The typed cause above is queued on stderr; give a live reader the
		// chance to see it, but never let a dead one hold the exit.
		_ = stderrSink.CloseWithin(stderrFlushTimeout)
	}
	return code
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
