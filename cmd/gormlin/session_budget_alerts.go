package main

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// sessionBudgetAlerts turns a usage threshold crossing into one alert event in
// the alerts store, which the in-app list and the toast delivery both read.
// The event id names the conversation and threshold, so a threshold is
// recorded once per conversation per process; the usage store only reports a
// crossing from the request that crosses it, so a restart does not repeat it.
func sessionBudgetAlerts(store *alerts.Store, log *slog.Logger) func(usage.BudgetCrossing) {
	return func(c usage.BudgetCrossing) {
		id := fmt.Sprintf("session-budget:%s:%d", c.Conversation, c.Percent)
		reason := fmt.Sprintf("This conversation has used %d%% of its %d-token session budget (%d tokens). Turns are not held.",
			c.Percent, c.Budget, c.Tokens)
		store.Record(seam.AlertEvent{ID: id, EventKind: seam.AlertSessionBudget, Source: "usage",
			ConversationID: string(c.Conversation), Reason: reason, ObservedAt: c.At.Format(time.RFC3339Nano)})
		log.Info("session budget alert recorded", "module", "alerts", "event_id", id,
			"conversation_id", c.Conversation, "percent", c.Percent, "tokens", c.Tokens, "budget", c.Budget)
	}
}
