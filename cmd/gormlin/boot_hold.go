package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// boot.go holds the records below the launch level from the moment the log file opens (diag/boot_hold.go): the
// level chosen in Admin is read only when the configuration authority opens, after homes.Open, so the homes'
// receipts (the jobs layout migration's among them) were dropped at the WARN default. The first delivery of the
// configured level releases them, judged at that level (applyLoggingLevel); a boot that fails first writes them
// all (failBoot), because no level will ever be read for it.

// replayEarlyLog writes what the early logger (stderr and ring only: profile prep, config seed, single-instance
// claim) logged before the file opened into the file, and from then on sends the early logger's records there too
// (diag/early_buffer.go). Its receipt is INFO, so at the WARN default it waits in the boot hold like the rest;
// records beyond the bound are counted and the receipt is a WARN.
func replayEarlyLog(log *slog.Logger, early *diag.EarlyBuffer, file slog.Handler) {
	out := early.ReplayInto(file)
	attrs := []any{"module", "cli", "receipt", true, "stage", "diag-sinks", "written", out.Written,
		"dropped", out.Dropped, "failed", out.Failed, "limit", diag.DefaultEarlyBufferLimit, "marker", diag.AttrEarly}
	if out.Dropped > 0 || out.Failed > 0 {
		log.Warn("early boot log written to the file",
			append(attrs, "effect", "records logged before the log file opened beyond the bound are only on stderr and in the ring")...)
		return
	}
	log.Info("early boot log written to the file", attrs...)
}

// releaseBootHold ends the hold on handler (or on log's handler when nil) and logs what it wrote. Nothing is
// logged once the hold is gone (every later configuration revision).
func releaseBootHold(log *slog.Logger, handler *diag.Handler, all bool, cause string) {
	if log == nil {
		return
	}
	if handler == nil {
		h, ok := log.Handler().(*diag.Handler)
		if !ok {
			return
		}
		handler = h
	}
	out, held := handler.ReleaseHeld(all)
	if !held {
		return
	}
	attrs := []any{"module", "cli", "receipt", true, "cause", cause, "held", out.Held, "written", out.Written,
		"below_level", out.BelowLevel, "overflow", out.Overflow, "hold_limit", diag.DefaultBootHoldLimit}
	if out.Overflow > 0 {
		log.Log(context.Background(), slog.LevelWarn, "boot log hold released",
			append(attrs, "effect", "records logged after the hold filled, before the configured level was read, are not in the log")...)
		return
	}
	log.Info("boot log hold released", attrs...)
}
