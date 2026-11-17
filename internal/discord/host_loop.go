package discord

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// discordGap is the least time between two looks that changes started: the
// main conversation reports work with every line it writes, and the host sends
// at most one delivery per look.
const discordGap = 2 * time.Second

// run looks once at start, then when the Discord settings are saved, the
// Gateway session authenticates or is lost, the conversations Discord follows
// write something (WorkChanged), a lost connection's reconnect wait ends, a
// rate-limited delivery may be sent again, a sent delivery may have more
// behind it, or a failed read is retried.
func (h *Host) run() {
	defer close(h.done)
	saved := h.admin.Subscribe()
	defer saved.Close()
	go func() {
		for {
			select {
			case <-h.ctx.Done():
				return
			case <-saved.C():
				h.sessionChanged()
			}
		}
	}()
	h.log.Info("discord host started", "module", "discord", "receipt", true,
		"wakes_on", "settings saved, Gateway session authenticated or lost, conversation work, a reconnect wait ending, a delivery's retry or pacing time, a failed read's retry")
	retry := statewatch.Backoff{First: discordGap, Max: time.Minute}
	statewatch.Loop{Wake: h.wake.C(), Gap: discordGap, Pass: func(now time.Time) time.Time {
		unreadable := h.reconcile()
		sent, retryAt, failed := h.deliverOne()
		next := h.reconnectAt(now)
		if sent {
			next = earliest(next, now.Add(discordGap))
		}
		next = earliest(next, retryAt)
		if unreadable || failed {
			next = earliest(next, now.Add(retry.Next()))
		} else {
			retry.Reset()
		}
		return next
	}}.Run(h.ctx)
}

// WorkChanged says a conversation Discord follows wrote something: an answer
// to project or an inbox item to settle.
func (h *Host) WorkChanged() {
	if h != nil {
		h.wake.Raise()
	}
}

// sessionChanged wakes the host and the alert delivery: the settings or the
// Gateway session moved.
func (h *Host) sessionChanged() {
	h.wake.Raise()
	h.readiness.WakeAll()
}

// SubscribeAlertReadiness returns a signal raised when the alert destination
// or its session may have changed (alerts.DiscordDelivery waits on it).
func (h *Host) SubscribeAlertReadiness() *statewatch.Signal {
	return h.readiness.Subscribe()
}

// reconnectAt is when a lost connection's wait ends; zero when none waits.
func (h *Host) reconnectAt(now time.Time) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.retryAt.After(now) {
		return h.retryAt
	}
	return time.Time{}
}

func earliest(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}
