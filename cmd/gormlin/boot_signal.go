package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
)

// bootQuitSignals are the OS's ordinary requests to quit: Ctrl-C and the
// terminate request sent by logout, launchd, systemd and `kill`. Each runs the
// same orderly shutdown as Quit. SIGKILL cannot be caught and stays a crash.
var bootQuitSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

type bootWindowLifetimeKey struct{}
type bootWindowQuitKey struct{}

// bootQuitRoute is where a quit signal goes. Until the window lifetime owns
// quitting (handBootQuitToWindow), a signal cancels boot's context, so a boot
// stage, a failed boot, or a launch that never reaches the window still ends.
// Once the window owns it, a signal is a quit request the window lifetime
// reads, so the orderly close (and Stay) runs instead of a torn-down context.
type bootQuitRoute struct {
	requests   chan struct{}
	windowOwns atomic.Bool
}

type bootQuitSignal struct {
	signal os.Signal
	route  string
}

func withBootWindowLifetime(ctx context.Context, window bool) context.Context {
	return context.WithValue(ctx, bootWindowLifetimeKey{}, window)
}
func bootWindowQuitRequests(ctx context.Context) <-chan struct{} {
	if route, _ := ctx.Value(bootWindowQuitKey{}).(*bootQuitRoute); route != nil {
		return route.requests
	}
	return nil
}

// handBootQuitToWindow is called by runWindow on entry: from then on a quit
// signal is buffered for runWindowLifetime instead of cancelling boot.
func handBootQuitToWindow(ctx context.Context) {
	if route, _ := ctx.Value(bootWindowQuitKey{}).(*bootQuitRoute); route != nil {
		route.windowOwns.Store(true)
	}
}

// notifyBootQuit cancels the returned context on the first quit signal (a
// windowed launch, once runWindow owns quitting, gets a quit request). The
// receipt is written through log once it exists (the signal can arrive before
// the diag sinks are built), naming the signal so the clean shutdown that
// follows is attributable. Once log exists the receipt is written before the
// cancel or quit request, so the shutdown it starts cannot close the log file
// first (a separate writer goroutine used to race that close).
func notifyBootQuit(parent context.Context) (ctx context.Context, stop func(), receipt func(*slog.Logger)) {
	ctx, cancel := context.WithCancel(parent)
	quit := &bootQuitRoute{requests: make(chan struct{}, 1)}
	ctx = context.WithValue(ctx, bootWindowQuitKey{}, quit)
	window, _ := parent.Value(bootWindowLifetimeKey{}).(bool)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, bootQuitSignals...)
	var mu sync.Mutex // guards log and pending
	var log *slog.Logger
	var pending []bootQuitSignal // signals that came before log existed
	// "shutdown receipt" is crash evidence (diag/crash_evidence.go), so it is
	// written at the WARN default too: how the session was asked to end.
	note := func(log *slog.Logger, s bootQuitSignal) {
		log.Info("shutdown receipt", "module", "cli", "receipt", true, "stage", "quit-signal",
			"decision_point", "quit_signal", "signal", signalName(s.signal), "route", s.route)
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-signals:
				// Before runWindow owns quitting nobody reads quit.requests, so a
				// request there would be lost and the process would ignore SIGTERM.
				route := "boot_cancel"
				if window && quit.windowOwns.Load() {
					route = "window_quit_request"
				}
				mu.Lock()
				if log != nil {
					note(log, bootQuitSignal{signal: s, route: route})
				} else if len(pending) < 4 {
					pending = append(pending, bootQuitSignal{signal: s, route: route})
				}
				mu.Unlock()
				if route == "window_quit_request" {
					select {
					case quit.requests <- struct{}{}:
					default:
					}
				} else {
					cancel()
				}
			case <-done:
				return
			}
		}
	}()
	stop = func() { signal.Stop(signals); close(done); cancel() }
	receipt = func(l *slog.Logger) {
		mu.Lock()
		defer mu.Unlock()
		log = l
		for _, s := range pending {
			note(l, s)
		}
		pending = nil
	}
	return ctx, stop, receipt
}

// signalName is the conventional name; os.Signal.String gives prose
// ("terminated") that cannot be searched for.
func signalName(s os.Signal) string {
	switch s {
	case syscall.SIGTERM:
		return "SIGTERM"
	case os.Interrupt:
		return "SIGINT"
	}
	return s.String()
}
