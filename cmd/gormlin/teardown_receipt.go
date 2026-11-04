package main

import (
	"context"
	"log/slog"
	"time"
)

// teardownWatchInterval is how often a still-running shutdown step says so.
const teardownWatchInterval = 5 * time.Second

// timedTeardown runs one ordered-shutdown step and writes a receipt with its
// elapsed time. While the step is still running it warns every
// teardownWatchInterval with the step name, so a quit that stalls names the
// owner it is waiting on instead of going silent after the last receipt.
// Each progress func adds that owner's own sub-step to the warning and to
// the receipt. The step's behavior and bounds are unchanged.
func timedTeardown(log *slog.Logger, step string, fn func(), progress ...func() []any) {
	if log == nil {
		log = slog.Default()
	}
	started := time.Now()
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(teardownWatchInterval)
		defer tick.Stop()
		warned := false
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				// Warn once when the step first overruns; later ticks repeat at DEBUG.
				level := slog.LevelDebug
				if !warned {
					warned, level = true, slog.LevelWarn
				}
				log.Log(context.Background(), level, "teardown still waiting", append(teardownAttrs(step, started, progress), "effect", "shutdown_delayed_until_step_finishes")...)
			}
		}
	}()
	defer func() {
		close(done)
		log.Info("teardown receipt", teardownAttrs(step, started, progress)...)
	}()
	fn()
}

func teardownAttrs(step string, started time.Time, progress []func() []any) []any {
	attrs := []any{"module", "cli", "receipt", true, "stage", "teardown", "step", step,
		"elapsed_ms", time.Since(started).Milliseconds()}
	for _, p := range progress {
		if p != nil {
			attrs = append(attrs, p()...)
		}
	}
	return attrs
}
