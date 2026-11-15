package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

// bootQuitSignals are the OS's ordinary requests to quit: Ctrl-C and the
// terminate request sent by logout, launchd, systemd and `kill`. Each runs the
// same orderly shutdown as Quit. SIGKILL cannot be caught and stays a crash.
var bootQuitSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

type bootWindowLifetimeKey struct{}
type bootWindowQuitKey struct{}

func withBootWindowLifetime(ctx context.Context, window bool) context.Context {
	return context.WithValue(ctx, bootWindowLifetimeKey{}, window)
}
func bootWindowQuitRequests(ctx context.Context) <-chan struct{} {
	ch, _ := ctx.Value(bootWindowQuitKey{}).(chan struct{})
	return ch
}

// notifyBootQuit cancels the returned context on the first quit signal. The
// receipt is written through log once it exists (the signal can arrive before
// the diag sinks are built), naming the signal so the clean shutdown that
// follows is attributable.
func notifyBootQuit(parent context.Context) (ctx context.Context, stop func(), receipt func(*slog.Logger)) {
	ctx, cancel := context.WithCancel(parent)
	requests := make(chan struct{}, 1)
	ctx = context.WithValue(ctx, bootWindowQuitKey{}, requests)
	window, _ := parent.Value(bootWindowLifetimeKey{}).(bool)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, bootQuitSignals...)
	got := make(chan os.Signal, 1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-signals:
				select {
				case got <- s:
				default:
				}
				if window {
					select {
					case requests <- struct{}{}:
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
	receipt = func(log *slog.Logger) {
		go func() {
			select {
			case s := <-got:
				log.Info("boot: quit signal received; running the clean shutdown", "module", "cli", "receipt", true,
					"decision_point", "quit_signal", "signal", signalName(s))
			case <-done:
				select {
				case s := <-got:
					log.Info("boot: quit signal received; running the clean shutdown", "module", "cli", "receipt", true,
						"decision_point", "quit_signal", "signal", signalName(s))
				default:
				}
			}
		}()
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
