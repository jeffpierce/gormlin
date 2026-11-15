package main

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Coalesce observed changes without doing storage IO on the sole native event
// consumer. The ordinary-work owner joins this writer before close capture.
func (b *browserWiring) queueLibraryEventSave() {
	b.libraryEventMu.Lock()
	b.libraryEventPending = true
	if b.libraryEventRunning {
		b.libraryEventMu.Unlock()
		return
	}
	ctx, finish, err := b.beginOrdinaryWork(context.Background())
	if err != nil {
		b.libraryEventMu.Unlock()
		return
	} // close capture retains current memory
	b.libraryEventRunning = true
	b.libraryEventMu.Unlock()
	go func() {
		defer finish()
		owned := true
		defer func() {
			if owned {
				b.libraryEventMu.Lock()
				b.libraryEventRunning = false
				pending := b.libraryEventPending
				b.libraryEventMu.Unlock()
				if pending && ctx.Err() != nil {
					b.mu.Lock()
					resumed := !b.workClosing && !b.shuttingDown
					b.mu.Unlock()
					if resumed {
						b.queueLibraryEventSave()
					}
				}
			}
		}()
		delay := time.Second
		for {
			b.libraryEventMu.Lock()
			if ctx.Err() != nil {
				b.libraryEventMu.Unlock()
				return
			}
			if !b.libraryEventPending {
				b.libraryEventRunning = false
				owned = false
				b.libraryEventMu.Unlock()
				return
			}
			b.libraryEventPending = false
			b.libraryEventMu.Unlock()
			err := b.saveLibraryContext(ctx)
			if err == nil {
				delay = time.Second
				continue
			}
			b.libraryEventMu.Lock()
			b.libraryEventPending = true
			b.libraryEventMu.Unlock()
			if ctx.Err() != nil || errors.Is(err, errBrowserSessionFenced) {
				return
			}
			b.log.Warn("browser event persistence retry scheduled", "module", "browser", "receipt", true,
				"effect", "observed_changes_retained_in_memory", "retry_ms", delay.Milliseconds(), "cause_receipt", "browser session queue failed or browser history operation failed")
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if delay < 30*time.Second {
				delay *= 2
				if delay > 30*time.Second {
					delay = 30 * time.Second
				}
			}
		}
	}()
}

func browserDebugEnabled(log *slog.Logger) bool {
	if log == nil {
		return false
	}
	if h, ok := log.Handler().(interface{ ModuleEnabled(string, slog.Level) bool }); ok {
		return h.ModuleEnabled("browser", slog.LevelDebug)
	}
	return log.Enabled(context.Background(), slog.LevelDebug)
}
