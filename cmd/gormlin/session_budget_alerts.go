package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// sessionBudgetSource is what lists session-budget crossings: the usage store,
// which derives them from the usage log's totals and the live budget.
type sessionBudgetSource interface {
	SessionBudgetCrossings(context.Context) []usage.BudgetCrossing
}

// sessionBudgetAlerts makes each threshold a conversation is past one alert
// event in the in-app list and for the toast delivery. Nothing is recorded: the
// events are derived from the usage log on every read, so they are the same
// after a restart. The event id names the conversation and threshold.
func sessionBudgetAlerts(source sessionBudgetSource) func(context.Context) []seam.AlertEvent {
	return func(ctx context.Context) []seam.AlertEvent {
		crossings := source.SessionBudgetCrossings(ctx)
		out := make([]seam.AlertEvent, 0, len(crossings))
		for _, c := range crossings {
			reason := sessionBudgetAlertReason(c)
			if reason == "" {
				continue // Unqualified evidence must not become a current warning.
			}
			out = append(out, seam.AlertEvent{ID: fmt.Sprintf("session-budget:%s:%d", c.Conversation, c.Percent), EventKind: seam.AlertSessionBudget,
				Source: "usage", ConversationID: string(c.Conversation), Reason: reason, ObservedAt: c.At.Format(time.RFC3339Nano)})
		}
		return out
	}
}

// The alert identity names a threshold, not an exact current percentage. Its
// wording and subtotal must agree with the evidence that proves that crossing.
func sessionBudgetAlertReason(c usage.BudgetCrossing) string {
	var reason string
	switch c.Basis {
	case "measured":
		reason = fmt.Sprintf("This conversation has reached the %d%% threshold of its %d-token session budget (%d recorded tokens).",
			c.Percent, c.Budget, c.Standing.Tokens)
	case "known_subtotal":
		if c.Standing.ObservedTokens == nil {
			return ""
		}
		reason = fmt.Sprintf("Recorded usage is at least %d%% of this conversation's %d-token session budget (%d observed tokens); complete usage is unavailable.",
			c.Percent, c.Budget, *c.Standing.ObservedTokens)
	case "estimated":
		reason = fmt.Sprintf("Estimated usage has reached the %d%% threshold of this conversation's %d-token session budget (%d known and estimated tokens).",
			c.Percent, c.Budget, c.Standing.Tokens)
		if c.Standing.Coverage == seam.UsageSessionBudgetPartialEstimated {
			reason += " Some usage is unavailable."
		}
	default:
		return ""
	}
	return reason + " Turns are not held."
}

// installSessionBudgetAlerts wires the derived events when the policy reader is
// the usage store.
func installSessionBudgetAlerts(store *alerts.Store, policy any) {
	if source, ok := policy.(sessionBudgetSource); ok {
		store.AddDerivedEvents(sessionBudgetAlerts(source))
	}
}
