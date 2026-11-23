package main

import (
	"context"
	"log/slog"
	"time"
)

// startAfterPublish starts the native toast, taskbar badge and Discord
// deliveries once the page has been told the host is ready. Each one's first
// step primes its channel (alerts.Store.PrimeChannelDelivery: every event
// present now is marked skipped_startup, so an old hold or failure is not
// toasted again), and that reads every Jobs run and goal. On the lead's data
// the toast prime alone held the composition step for 857 ms, waiting on the
// same jobs-home read that held the tray's work count for 1137 ms; nothing the
// chat paints or sends depends on it.
//
// What changes for a person: an event that first appears in the moments between
// the end of composition and the end of this prime is marked skipped_startup
// and is not toasted (it still shows in the in-app alert list). Before, that
// window was closed because the prime ran before the goal and job pumps. A
// delivery that cannot start leaves the in-app list working; each failure is
// logged with its effect.
func (d *alertDeliveries) startAfterPublish(ctx context.Context, log *slog.Logger) {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.closed || d.published {
		d.mu.Unlock()
		return
	}
	d.published = true
	discord := d.discord
	d.mu.Unlock()

	started := time.Now()
	noteNativeAlertStart(log, d.Start(ctx))
	nativeMs := time.Since(started).Milliseconds()
	discordMs := int64(0)
	if discord != nil {
		discordStarted := time.Now()
		if err := discord.Start(ctx); err != nil {
			log.Warn("alerts discord delivery failed to start", "module", "alerts", "error_type", "sink_start",
				"effect", "discord_alerts_not_delivered", "error", err.Error())
		}
		discordMs = time.Since(discordStarted).Milliseconds()
	}
	log.Info("alert deliveries started after publish", "module", "alerts", "native_ms", nativeMs,
		"discord_attached", discord != nil, "discord_ms", discordMs,
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
}
