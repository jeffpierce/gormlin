package main

import (
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/nativealert"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// When the Gormlin UI's own renderer process dies (out of memory, a crash, a
// kill), the CEF browser object survives and a navigation spawns a fresh
// renderer. The host keeps running turns throughout; only the page is gone.
// shellRecovery reloads the packaged shell document and confirms recovery by
// the renderer channel's next activation, which already replays host state.
// A crash loop or a reload that never activates is not retried forever: the
// operator gets a native alert naming the cause, then Gormlin quits cleanly.
const (
	shellRecoveryWindow            = 2 * time.Minute
	shellRecoveryMaxInWindow       = 3
	shellRecoveryActivationTimeout = 30 * time.Second
	shellRecoveryNavigateAttempts  = 3
	shellRecoveryNavigateBackoff   = 500 * time.Millisecond
)

type shellRecovery struct {
	log      *slog.Logger
	navigate func(target string) error
	closing  func() bool
	alert    func(nativealert.Alert) error
	now      func() time.Time

	lost     chan struct{}
	lostOnce sync.Once

	effectMu       sync.Mutex // serializes navigation admission with attempt replacement/activation
	mu             sync.Mutex
	paused, closed bool
	workers        int
	workersChanged chan struct{}
	epoch          uint64
	crashes        []time.Time
	pending        *shellRecoveryAttempt
	// exhausted is set by the first giveUp. After it, Gormlin is quitting:
	// no second alert, no further reload navigation.
	exhausted bool
}

type shellRecoveryAttempt struct {
	epoch        uint64
	id           string
	status       string
	count        int
	started      time.Time
	deadline     *time.Timer
	deadlineDone func()
	cancelled    chan struct{}
	cancelOnce   sync.Once
}

func newShellRecovery(log *slog.Logger, navigate func(string) error, closing func() bool) *shellRecovery {
	return &shellRecovery{log: log, navigate: navigate, closing: closing, alert: nativealert.Show,
		now: time.Now, lost: make(chan struct{})}
}

// Lost is closed when recovery gave up; the window run then ends cleanly.
func (r *shellRecovery) Lost() <-chan struct{} { return r.lost }

// RendererGone is called from the shell event observer and returns promptly.
func (r *shellRecovery) RendererGone(handle cef.Handle, info cef.RenderGoneInfo) {
	r.effectMu.Lock()
	defer r.effectMu.Unlock()
	r.mu.Lock()
	epoch := r.epoch
	r.mu.Unlock()
	if r.workClosing() {
		r.log.Info("shell.renderer.recovery_skipped", "module", string(seam.ModuleShell), "receipt", true,
			"handle", handle, "status", info.StatusName(), "reason", "window_closing")
		return
	}
	now := r.now()
	attempt := &shellRecoveryAttempt{epoch: epoch, id: string(seam.NewOpaqueID()), status: info.StatusName(), started: now, cancelled: make(chan struct{})}
	r.mu.Lock()
	if r.paused || r.closed || epoch != r.epoch {
		r.mu.Unlock()
		return
	}
	if r.exhausted {
		r.mu.Unlock()
		r.skipExhausted(attempt.id, info.StatusName())
		return
	}
	kept := r.crashes[:0]
	for _, at := range r.crashes {
		if now.Sub(at) < shellRecoveryWindow {
			kept = append(kept, at)
		}
	}
	r.crashes = append(kept, now)
	attempt.count = len(r.crashes)
	if previous := r.pending; previous != nil {
		previous.cancel()
		r.stopDeadlineLocked(previous)
	}
	r.pending = attempt
	r.mu.Unlock()
	if attempt.count > shellRecoveryMaxInWindow {
		r.giveUp(attempt, "crash_loop", fmt.Errorf("the UI renderer ended %d times within %d minutes",
			attempt.count, int(shellRecoveryWindow/time.Minute)))
		return
	}
	r.log.Warn("shell.renderer.recovering", "effect", "window_page_reloading", "module", string(seam.ModuleShell), "receipt", true,
		"operation_id", attempt.id, "handle", handle, "status", info.StatusName(),
		"error_code", info.Code, "crashes_in_window", attempt.count,
		"window_seconds", int(shellRecoveryWindow/time.Second), "action", "reload_shell_document")
	r.startWorker(attempt, func() { r.reload(attempt) })
}

func (r *shellRecovery) reload(attempt *shellRecoveryAttempt) {
	query := url.Values{}
	query.Set("recovered", "renderer")
	query.Set("status", attempt.status)
	query.Set("cause", rendererStopCause(attempt.status))
	query.Set("count", strconv.Itoa(attempt.count))
	query.Set("recovery_id", attempt.id)
	target := cef.ShellURL + "?" + query.Encode()
	var err error
	for try := 1; try <= shellRecoveryNavigateAttempts; try++ {
		if r.workClosing() {
			r.log.Info("shell.renderer.recovery_skipped", "module", string(seam.ModuleShell), "receipt", true,
				"operation_id", attempt.id, "reason", "window_closing")
			return
		}
		if r.isExhausted() {
			r.skipExhausted(attempt.id, attempt.status)
			return
		}
		current := false
		err, current = r.navigateCurrent(attempt, target)
		if !current {
			return
		}
		if err == nil {
			break
		}
		r.log.Warn("shell.renderer.reload_refused", "effect", "window_reload_retried_or_given_up", "module", string(seam.ModuleShell), "receipt", true,
			"operation_id", attempt.id, "try", try, "max_tries", shellRecoveryNavigateAttempts, "cause", err.Error())
		if try < shellRecoveryNavigateAttempts {
			timer := time.NewTimer(time.Duration(try) * shellRecoveryNavigateBackoff)
			select {
			case <-attempt.cancelled:
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
	if err != nil {
		r.giveUp(attempt, "reload_refused", err)
		return
	}
	r.mu.Lock()
	if r.pending == attempt && !r.paused && !r.closed {
		attempt.deadlineDone = r.retainWorkerLocked()
		attempt.deadline = time.AfterFunc(shellRecoveryActivationTimeout, func() {
			defer attempt.deadlineDone()
			r.activationTimedOut(attempt)
		})
	}
	r.mu.Unlock()
}

// Activated is called on every validated shell channel activation. Only an
// activation after a recorded crash is a recovery.
func (r *shellRecovery) Activated() {
	r.effectMu.Lock()
	defer r.effectMu.Unlock()
	r.mu.Lock()
	attempt := r.pending
	r.pending = nil
	if attempt != nil {
		attempt.cancel()
		r.stopDeadlineLocked(attempt)
	}
	r.mu.Unlock()
	if attempt == nil {
		return
	}
	r.log.Info("shell.renderer.recovered", "module", string(seam.ModuleShell), "receipt", true,
		"operation_id", attempt.id, "previous_status", attempt.status, "crashes_in_window", attempt.count,
		"duration_ms", r.now().Sub(attempt.started).Milliseconds())
}

func (r *shellRecovery) activationTimedOut(attempt *shellRecoveryAttempt) {
	r.mu.Lock()
	current := r.pending == attempt

	r.mu.Unlock()
	if !current || r.workClosing() {
		return
	}
	r.giveUp(attempt, "no_activation", fmt.Errorf("the reloaded UI did not report ready within %d seconds",
		int(shellRecoveryActivationTimeout/time.Second)))
}

func (r *shellRecovery) isExhausted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.exhausted
}

func (r *shellRecovery) skipExhausted(operationID, status string) {
	r.log.Info("shell.renderer.recovery_skipped", "module", string(seam.ModuleShell), "receipt", true,
		"operation_id", operationID, "status", status, "reason", "already_exhausted")
}

func (r *shellRecovery) giveUp(attempt *shellRecoveryAttempt, reason string, cause error) {
	r.mu.Lock()
	if r.paused || r.closed || attempt.epoch != r.epoch || r.pending != attempt {
		r.mu.Unlock()
		return
	}
	already := r.exhausted
	r.exhausted = true
	if pending := r.pending; pending != nil && pending.deadline != nil {
		r.stopDeadlineLocked(pending)
	}
	r.pending = nil
	r.mu.Unlock()
	if already {
		r.skipExhausted(attempt.id, attempt.status)
		return
	}
	r.log.Error("shell.renderer.recovery_exhausted", "effect", "gormlin_closes_after_alert", "module", string(seam.ModuleShell), "receipt", true,
		"operation_id", attempt.id, "reason", reason, "status", attempt.status,
		"crashes_in_window", attempt.count, "cause", cause.Error(), "action", "native_alert_then_quit")
	body := fmt.Sprintf("The page inside Gormlin's window stopped because %s, and Gormlin could not restore it: %s.\n\n"+
		"Gormlin will close now. Your conversations are saved. Reopen Gormlin to continue; "+
		"Admin > Diagnostics shows this event (operation %s).", rendererStopCause(attempt.status), cause.Error(), attempt.id)
	r.startWorker(attempt, func() {
		if err := r.alert(nativealert.Alert{Title: "Gormlin's window stopped working", Body: body}); err != nil {
			r.log.Error("shell.renderer.alert_failed", "effect", "operator_not_told_why_window_closed", "module", string(seam.ModuleShell), "receipt", true,
				"operation_id", attempt.id, "cause", err.Error())
		}
		r.lostOnce.Do(func() { close(r.lost) })
	})
}

// rendererStopCause is the operator's words for a renderer termination status
// (cef.RenderGoneInfo.StatusName), read after "because". The native alert uses
// it, and the reload address carries it to the page's recovery notice, so one
// table names every status.
func rendererStopCause(status string) string {
	switch status {
	case "out_of_memory":
		return "it ran out of memory"
	case "process_crashed":
		return "it crashed"
	case "process_was_killed":
		return "it was killed"
	case "abnormal_termination":
		return "it ended abnormally"
	case "launch_failed":
		return "it could not start"
	case "integrity_failure":
		return "an integrity check failed"
	default:
		return "its process ended (" + strings.ReplaceAll(status, "_", " ") + ")"
	}
}
