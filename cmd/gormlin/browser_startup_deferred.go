package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
)

// startupDeferred reports whether StartAttempt stopped before phase B, so the
// composition must start runDeferredStartup after Publish.
func (b *browserWiring) startupDeferred() bool {
	b.startupState.mu.Lock()
	defer b.startupState.mu.Unlock()
	return b.startupState.phaseBHeld
}

// bindWhenStartupCompletes records what to run once phase B has finished and
// reports whether it did. When it did not (nothing was deferred) the caller runs
// the function itself.
func (b *browserWiring) bindWhenStartupCompletes(run func()) bool {
	state := &b.startupState
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.phaseBHeld {
		return false
	}
	state.onReady = run
	return true
}

// runDeferredStartup is phase B: it waits for the chat's first paint (or the
// gate's timeout or no-UI release), then restores the saved tabs, navigates and
// finishes, from the same persistent cursor StartAttempt used. The composition
// has already published, so nothing retries it: a failed step is logged by the
// step loop ("browser startup retained", with the real cause) and tried again
// here on the same backoff the automatic startup uses, until the window closes.
// Start it with `go` after Publish has armed the gate.
func (b *browserWiring) runDeferredStartup(lifetime context.Context) {
	state := &b.startupState
	state.mu.Lock()
	held, gate, args := state.phaseBHeld, state.paint, state.args
	state.mu.Unlock()
	if !held || gate == nil {
		return
	}
	if _, _, err := gate.Wait(lifetime); err != nil {
		b.log.Info("browser startup wait ended before the chat painted", "module", "browser", "cause", err,
			"effect", "saved tabs were not restored because the window is closing")
		return
	}
	delay := 250 * time.Millisecond
	for lifetime.Err() == nil {
		if err := b.finishDeferredStartup(lifetime, args); err == nil {
			return
		}
		select {
		case <-lifetime.Done():
			return
		case <-time.After(delay):
		}
		if delay *= 2; delay > 10*time.Second {
			delay = 10 * time.Second
		}
	}
}

func (b *browserWiring) finishDeferredStartup(lifetime context.Context, args startupArgs) error {
	state := &b.startupState
	state.mu.Lock()
	defer state.mu.Unlock()
	if err := b.runStartupSteps(lifetime, lifetime, b.startupSteps(lifetime, lifetime, args), false, args); err != nil {
		return err
	}
	state.phaseBHeld = false
	if state.onReady != nil {
		state.onReady()
		state.onReady = nil
	}
	b.log.Info("browser startup finished after chat first paint", "module", "browser",
		"ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	return nil
}

// chatFirstPaint is the hook the composition puts in bridge.Deps.ChatFirstPaint: the page's
// chat.first_paint event opens the gate that phase B waits on.
func (b *browserWiring) chatFirstPaint() bridge.ChatFirstPaintHandler {
	if b.startupState.paint == nil {
		return nil
	}
	return b.startupState.paint.Paint
}

// noUI opens the gate because the page cannot report a paint. Safe on a nil receiver.
func (b *browserWiring) noUI(reason string) {
	if b != nil && b.startupState.paint != nil {
		b.startupState.paint.NoUI(reason)
	}
}
