package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// browserPaintTimeout is how long after Publish the browser may be held for the
// chat. A page that never reports its paint (an old build, an error screen) must
// not keep the browser from starting.
const browserPaintTimeout = 4 * time.Second

// The three reasons the browser's restore and first navigation stop waiting.
const (
	browserReleasePaint   = "paint"   // the chat reported its first paint (chat.first_paint)
	browserReleaseTimeout = "timeout" // browserPaintTimeout passed after Publish
	browserReleaseNoUI    = "no_ui"   // no page can paint: it refused the ready message
)

// browserPaintGate holds the browser's restore_tabs, initial_navigation and ready
// steps until the chat is on screen, so restoring tabs and loading a web page do
// not compete with the first paint. It opens once, on the first of the chat's
// first paint, the timeout armed by Publish, or NoUI. Later calls change nothing,
// so a paint that arrives after the timeout is harmless.
type browserPaintGate struct {
	log     *slog.Logger
	timeout time.Duration
	open    chan struct{}

	mu       sync.Mutex
	armedAt  time.Time
	timer    *time.Timer
	released bool
	cause    string
	at       time.Time
}

func newBrowserPaintGate(log *slog.Logger, timeout time.Duration) *browserPaintGate {
	return &browserPaintGate{log: log, timeout: timeout, open: make(chan struct{})}
}

// Arm starts the timeout clock. The composition calls it right after Publish, the
// moment the page can first be told the host is ready.
func (g *browserPaintGate) Arm() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.armedAt.IsZero() || g.released {
		return
	}
	g.armedAt = time.Now()
	g.timer = time.AfterFunc(g.timeout, func() { g.release(browserReleaseTimeout) })
}

// Paint is the bridge.Deps.ChatFirstPaint hook. It runs on the request goroutine
// and returns at once. A paint from the phone's page (surface browser_view) says
// nothing about the desktop window the browser child sits over, so it does not
// open the gate.
func (g *browserPaintGate) Paint(conversationID seam.OpaqueID, fields map[string]any) {
	if surface, _ := fields["surface"].(string); surface == "browser_view" {
		return
	}
	if !g.release(browserReleasePaint) {
		g.mu.Lock()
		cause, late := g.cause, time.Since(g.at)
		g.mu.Unlock()
		g.log.Debug("chat first paint after the browser gate opened", "module", "browser",
			"conversation_id", string(conversationID), "released_by", cause, "after_release_ms", late.Milliseconds())
	}
}

// NoUI opens the gate because no page can paint; reason is the page's failure.
func (g *browserPaintGate) NoUI(reason string) {
	if g.release(browserReleaseNoUI) {
		g.log.Warn("browser startup not held for the chat", "module", "browser", "cause", reason,
			"effect", "browser restore and first navigation start now because no page can report a paint")
	}
}

// release opens the gate and reports whether this call was the one that did.
func (g *browserPaintGate) release(cause string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.released {
		return false
	}
	g.released, g.cause, g.at = true, cause, time.Now()
	if g.timer != nil {
		g.timer.Stop()
	}
	close(g.open)
	return true
}

// Wait blocks until the gate opens or ctx ends, and returns what opened it.
// Callers wait only after Publish has armed the gate.
func (g *browserPaintGate) Wait(ctx context.Context) (cause string, waited time.Duration, err error) {
	start := time.Now()
	g.log.Info("browser startup waiting for chat first paint", "module", "browser",
		"timeout_ms", g.timeout.Milliseconds(), "ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	select {
	case <-g.open:
	case <-ctx.Done():
		return "", time.Since(start), fmt.Errorf("browser startup wait for chat first paint: %w", ctx.Err())
	}
	g.mu.Lock()
	cause = g.cause
	g.mu.Unlock()
	waited = time.Since(start)
	g.log.Info("browser startup released", "module", "browser", "cause", cause,
		"waited_ms", waited.Milliseconds(), "ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	return cause, waited, nil
}

// isOpen reports whether the gate has opened.
func (g *browserPaintGate) isOpen() bool {
	select {
	case <-g.open:
		return true
	default:
		return false
	}
}
