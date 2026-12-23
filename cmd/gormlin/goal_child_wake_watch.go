package main

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// childWakeRecheckGap is the least time between two rechecks of a held child
// wake that a change started: a burst of goal writes while work runs is one
// recheck at the end of it. childWakeFallback is the recheck of a held wake
// when nothing it watches changed. Variables only so a test can run the loop
// on a short clock.
var (
	childWakeRecheckGap = 30 * time.Second
	childWakeFallback   = statewatch.Backoff{First: time.Minute, Max: 30 * time.Minute}
)

// watchGoalChildWakes recovers goal child-job wakes once after the normal host
// is published, then again only when what the recovery reads may have changed.
// With no wake held it waits for the child observer's failure signal and
// nothing else. While a wake is held it is checked again when a goal file is
// written (goals.Store.Subscribe) or a chat's inbox changes (conversation.inbox),
// at most once per childWakeRecheckGap, when the observer signals, and after
// a fallback that starts at 1 minute and doubles to 30 minutes, for a change
// neither topic carries (a chat gaining a successor). An idle host with a held
// wake therefore rechecks a few times an hour, not every 30 s. Before this a
// held wake was rechecked every 30 s for as long as it stayed held, and each
// recheck listed the whole jobs archive once per held wake (gormlin_bugs:270).
// Uncertain claims stay held rather than replayed: the owning runtime decides.
func (w *windowStartup) watchGoalChildWakes() {
	changes, stop := w.childWakeChanges()
	defer stop()
	fallback := childWakeFallback
	lastCause, trigger := "", "startup"
	for w.ctx.Err() == nil {
		select { // a change before this pass is read by it
		case <-changes.C():
		default:
		}
		started := time.Now()
		err := w.retryGoalChildWakes(w.ctx)
		elapsed := time.Since(started).Milliseconds()
		if w.ctx.Err() != nil {
			return
		}
		if err == nil {
			if lastCause != "" {
				w.log.Info("goal child wake retry recovered", "module", "goals", "trigger", trigger)
			}
			lastCause = ""
			fallback.Reset()
			w.log.Debug("goal child wake recheck", "module", "goals", "trigger", trigger, "held", false, "elapsed_ms", elapsed,
				"next", "only when the child job observer reports a failure")
			select {
			case <-w.ctx.Done():
				return
			case <-w.childWakeRetrySignal():
				trigger = "observer_failure"
			}
			continue
		}
		cause, _ := diag.RedactOperatorSummary(err.Error())
		if chars := []rune(cause); len(chars) > 512 {
			cause = string(chars[:512])
		}
		if cause == "" {
			cause = "The child-wake owner returned an error."
		}
		if cause != lastCause {
			lastCause = cause
			w.log.Warn("goal child wake remains held", "module", "goals", "cause", lastCause,
				"effect", "retained child wake will be checked again when a goal or a chat inbox changes, without replaying uncertain delivery")
		}
		delay := fallback.Next()
		w.log.Debug("goal child wake recheck", "module", "goals", "trigger", trigger, "held", true, "elapsed_ms", elapsed,
			"next", "a goal write or chat inbox change (at most once per gap), the child job observer's failure signal, or the fallback",
			"gap_s", int(childWakeRecheckGap.Seconds()), "fallback_s", int(delay.Seconds()))
		if trigger = w.waitHeldChildWake(changes, delay, started); trigger == "" {
			return
		}
	}
}

// waitHeldChildWake waits for the next reason to recheck a held wake and names
// it; "" means the host is closing.
func (w *windowStartup) waitHeldChildWake(changes *statewatch.Signal, fallback time.Duration, last time.Time) string {
	timer := time.NewTimer(fallback)
	defer timer.Stop()
	select {
	case <-w.ctx.Done():
		return ""
	case <-w.childWakeRetrySignal():
		return "observer_failure"
	case <-timer.C:
		return "fallback"
	case <-changes.C():
		if wait := childWakeRecheckGap - time.Since(last); wait > 0 && !waitStartupRetry(w.ctx, wait) {
			return ""
		}
		return "state_change"
	}
}

// childWakeChanges is one signal raised by a goal file write or a chat inbox
// change; stop ends both subscriptions. Without a goal store or a published
// host the missing source never raises it (the fallback still rechecks).
func (w *windowStartup) childWakeChanges() (*statewatch.Signal, func()) {
	out := statewatch.NewSignal()
	var sources []*statewatch.Signal
	if w.goalStore != nil {
		sources = append(sources, w.goalStore.Subscribe())
	}
	w.mu.RLock()
	if w.normal != nil && w.published {
		sources = append(sources, w.normal.stateHub.Subscribe(seam.StateTopicConversationInbox))
	}
	w.mu.RUnlock()
	done := make(chan struct{})
	for _, source := range sources {
		statewatch.Relay(done, source.C(), out)
	}
	return out, func() {
		close(done)
		for _, source := range sources {
			source.Close()
		}
	}
}
