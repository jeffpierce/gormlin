package main

// activation.go -- area9-d3 activation half. The toast's action button carries a
// gormlin:// URI; Windows launches a NEW gormlin.exe to handle it. This file is
// the host side of that route:
//
//   - activationArgument recognises the URI in argv (main.go uses it BEFORE any
//     window exists, so a forwarded click never opens a second window).
//   - activationRelay carries a URI from wherever it arrived - this process's own
//     argv, or a secondary process over the single-instance pipe - to the alerts
//     authority that can resolve it, holding it if the authority is not composed
//     yet. A held activation is delivered, not dropped.
//
// The single-instance and alerts activation-lifecycle rules are the contracts.

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/defaultbrowser"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// pendingActivationLimit bounds held activations. The window is composed within
// seconds of boot, so this only ever holds the launching click plus a stray
// re-click; beyond it the oldest is dropped with a named cause.
const pendingActivationLimit = 8

// activationArgument finds the activation URI in the non-flag arguments.
//
// Windows passes it as a single positional argument. Anything not addressed to
// this host's protocol is left alone: other positional arguments are not this
// route's business, and guessing at one would route the operator somewhere they
// did not click.
func activationArgument(args []string) (string, bool) {
	for _, arg := range args {
		if alerts.IsActivationURI(arg) {
			return arg, true
		}
	}
	return "", false
}

// activationRelay joins the activation source to the alerts authority.
type activationRelay struct {
	ctx     context.Context
	log     *slog.Logger
	restart chan struct{}

	mu        sync.Mutex
	authority *alerts.Authority
	focus     alerts.WindowFocus
	pending   []string
	draining  bool

	// The default-browser route (activation_open_url.go): targets the OS handed
	// this process, held until the Browser can open them.
	openTarget     openTargetFunc
	pendingTargets []heldTarget
}

func newActivationRelay(ctx context.Context, log *slog.Logger) *activationRelay {
	if log == nil {
		log = slog.Default()
	}
	relay := &activationRelay{ctx: ctx, log: log, restart: make(chan struct{}, 1)}
	// macOS hands a notification click to this process directly; it joins the
	// same relay (held until the authority binds) as a Windows protocol launch.
	alerts.SetNativeActivationReceiver(relay.Deliver)
	// macOS delivers a clicked link as an Apple event inside this process.
	defaultbrowser.SetNativeReceiver(relay.deliverTarget)
	return relay
}

// Deliver routes one activation URI. Before the alerts authority exists the URI
// is held; after it exists the resolution runs on its own goroutine so a slow
// data-folder read never stalls the pipe listener that handed it over.
func (r *activationRelay) Deliver(uri string) {
	if r == nil {
		return
	}
	if raw, isTarget := singleinstance.OpenURLTarget(uri); isTarget {
		r.deliverTarget(defaultbrowser.SourceArgv, raw)
		return
	}
	r.mu.Lock()
	if len(r.pending) >= pendingActivationLimit {
		r.pending = r.pending[1:]
		r.log.Warn("activation queue full", "module", "alerts", "effect", "oldest_pending_click_dropped", "queue_capacity", pendingActivationLimit)
	}
	r.pending = append(r.pending, uri)
	r.startDrainLocked()
	r.mu.Unlock()
}

// Bind hands the relay the composed authority and the shell's focus path, then
// releases everything held so far in arrival order.
func (r *activationRelay) Bind(authority *alerts.Authority, focus alerts.WindowFocus) {
	if r == nil || authority == nil {
		return
	}
	authority.SetWindowFocus(focus)
	r.mu.Lock()
	r.authority = authority
	r.focus = focus
	r.startDrainLocked()
	r.mu.Unlock()
}

// startDrainLocked gives all held and live clicks one FIFO consumer.
func (r *activationRelay) startDrainLocked() {
	if r.draining || r.authority == nil || len(r.pending) == 0 {
		return
	}
	r.draining = true
	go func() {
		for {
			r.mu.Lock()
			if len(r.pending) == 0 || r.ctx.Err() != nil {
				r.draining = false
				r.mu.Unlock()
				return
			}
			uri, authority := r.pending[0], r.authority
			r.pending = r.pending[1:]
			r.mu.Unlock()
			r.resolve(authority, uri)
		}
	}()
}

// resolve runs one activation. Activate already logs the resolved target and its
// cause; a returned error is the authority's own typed refusal and is not
// re-wrapped into a second claim about what happened.
func (r *activationRelay) resolve(authority *alerts.Authority, uri string) {
	if uri == singleinstance.FocusPayload {
		r.mu.Lock()
		focus := r.focus
		r.mu.Unlock()
		if focus == nil {
			r.log.Warn("launch focus unavailable", "effect", "second_launch_does_not_raise_the_running_window", "module", "singleinstance", "receipt", true, "cause", "window_focus_not_bound")
			return
		}
		observed, err := focus()
		if err != nil {
			r.log.Warn("launch focus failed", "effect", "second_launch_does_not_raise_the_running_window", "module", "singleinstance", "receipt", true, "cause", err)
		} else {
			r.log.Info("launch focus observed", "module", "singleinstance", "receipt", true, "window_state", observed)
		}
		return
	}
	if _, err := authority.Activate(r.ctx, uri); err != nil {
		// Activate returns the window's raise failure after a resolved click; that
		// click did open its target (shell.window.raise names why the window did not).
		var raise *shell.WindowStateError
		if errors.As(err, &raise) {
			r.log.Warn("activation window not raised", "effect", "the_window_may_not_have_come_forward", "module", "alerts",
				"uri_bytes", len(uri), "error_type", "window_raise", "error", err.Error())
			return
		}
		r.log.Warn("activation not resolved", "effect", "notification_click_does_nothing", "module", "alerts",
			"uri_bytes", len(uri), "error_type", "activation", "error", err.Error())
	}
}

// watch forwards every activation a secondary process hands this primary over
// the single-instance pipe, until the host context ends.
func (r *activationRelay) watch(holder *singleinstance.Holder) {
	if r == nil || holder == nil || !holder.Primary() {
		return
	}
	activations := holder.Activations()
	go func() {
		for {
			select {
			case <-r.ctx.Done():
				return
			case uri, open := <-activations:
				if !open {
					return
				}
				r.deliverForwarded(uri)
			}
		}
	}()
}
