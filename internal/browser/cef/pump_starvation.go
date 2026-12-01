package cef

import (
	"log/slog"
	"sync/atomic"
	"time"
)

// starvationBoot approximates the process start; lag inside starvationStartupGrace
// of it is first-boot work (CEF initialization, first browser creation) that
// every launch repeats and an operator cannot act on.
var starvationBoot = time.Now()

const (
	// starvationStartupGrace is the window after boot in which lag over
	// starvationThreshold is an INFO receipt, not a WARN.
	starvationStartupGrace = 20 * time.Second
	// starvationRewarnAfter bounds WARNs from a pump that keeps flapping:
	// a new episode inside this window is logged at DEBUG.
	starvationRewarnAfter = 30 * time.Second
)

// starvationTracker turns per-fire lag samples into episodes: one WARN on the
// transition to starving, repeats at DEBUG, and one INFO when a fire is on time
// again. Owner thread only (the thread that calls the pump's fire), except
// teardown, which any thread may set.
type starvationTracker struct {
	starving   bool
	repeats    int
	lastWarn   time.Time
	episodeMax time.Duration
	// teardown names why the host began tearing down (the window close was
	// accepted, or native shutdown started). Page and engine teardown run on
	// the owner thread, so lag after it is expected and an INFO receipt.
	teardown atomic.Pointer[string]
}

// beginTeardown marks every later stall as part of teardown. The first cause wins.
func (t *starvationTracker) beginTeardown(cause string) { t.teardown.CompareAndSwap(nil, &cause) }

// lag records one over-threshold fire. expected marks platform-normal stalls
// (macOS menu tracking, live resize) that stay INFO.
func (t *starvationTracker) lag(log *slog.Logger, lag time.Duration, expected bool, attrs []any) {
	now := time.Now()
	if lag > t.episodeMax {
		t.episodeMax = lag
	}
	teardown := t.teardown.Load()
	startup := now.Sub(starvationBoot) < starvationStartupGrace
	switch {
	case expected:
		log.Info("cef.pump.starvation", append(attrs, "expected_cause", "appkit_menu_tracking_or_live_resize")...)
	case teardown != nil:
		log.Info("cef.pump.starvation", append(attrs, "receipt", true, "phase", "teardown",
			"teardown_cause", *teardown, "threshold_ms", starvationThreshold.Milliseconds())...)
	case startup:
		log.Info("cef.pump.starvation", append(attrs, "receipt", true, "phase", "startup",
			"startup_grace_ms", starvationStartupGrace.Milliseconds(), "threshold_ms", starvationThreshold.Milliseconds())...)
	case t.starving:
		t.repeats++
		log.Debug("cef.pump.starvation", append(attrs, "repeat", t.repeats)...)
	case !t.lastWarn.IsZero() && now.Sub(t.lastWarn) < starvationRewarnAfter:
		t.repeats = 0
		log.Debug("cef.pump.starvation", append(attrs, "phase", "flapping")...)
	default:
		t.repeats = 0
		t.lastWarn = now
		log.Info("cef.pump.starvation", append(attrs, "cause", "owner_thread_late_for_cef_work",
			"effect", "page_rendering_and_input_stall_until_pump_catches_up",
			"threshold_ms", starvationThreshold.Milliseconds())...)
	}
	t.starving = !expected && teardown == nil && !startup
}

// ok records an on-time fire and closes an open episode with an INFO.
func (t *starvationTracker) ok(log *slog.Logger) {
	if !t.starving {
		return
	}
	log.Info("cef.pump.starvation_recovered", "module", moduleBrowser, "receipt", true,
		"repeats", t.repeats, "worst_lag_ms", t.episodeMax.Milliseconds())
	t.starving, t.repeats, t.episodeMax = false, 0, 0
}
