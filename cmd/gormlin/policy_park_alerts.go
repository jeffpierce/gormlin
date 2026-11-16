package main

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// policyParkAlerts keeps exactly one ceiling_reached alert per active policy
// park in the alerts store (each park waits for its own ruling); the toast
// reports each ceiling stop once. The park host calls sync after each complete read
// of the active parks: a park seen for the first time is recorded, and a
// recorded park that is no longer active (granted, cancelled, settled) is
// retired. Both sides are in-process and end with the process.
type policyParkAlerts struct {
	store   *alerts.Store
	log     *slog.Logger
	alerted map[seam.OpaqueID]bool
}

func newPolicyParkAlerts(store *alerts.Store, log *slog.Logger) *policyParkAlerts {
	return &policyParkAlerts{store: store, log: log, alerted: make(map[seam.OpaqueID]bool)}
}

func policyParkAlertID(parkID seam.OpaqueID) string { return "policy-park:" + string(parkID) }

func policyParkAlertEvent(park seam.PolicyParkView) seam.AlertEvent {
	return seam.AlertEvent{ID: policyParkAlertID(park.ParkID), EventKind: seam.AlertCeilingReached, Source: "conversation",
		AttemptID: string(park.AttemptID), PolicyParkID: string(park.ParkID), OperationID: string(park.OperationID),
		ConversationID: string(park.ConversationID), Reason: park.Reason,
		ObservedAt: park.CreatedAt.UTC().Format(time.RFC3339Nano)}
}

// sync must only be given a complete active set; a partial read would retire
// alerts for parks that are still waiting.
func (a *policyParkAlerts) sync(active []seam.PolicyParkView) {
	if a == nil || a.store == nil {
		return
	}
	seen := make(map[seam.OpaqueID]bool, len(active))
	for _, park := range active {
		seen[park.ParkID] = true
		if a.alerted[park.ParkID] {
			continue
		}
		// The rule the request reached names the toast's lane and period and
		// makes every park under that rule one ceiling stop (one toast).
		stop, reached := alerts.CeilingStopOf(park)
		if reached {
			a.store.RecordCeilingStop(policyParkAlertEvent(park), stop)
		} else {
			a.store.Record(policyParkAlertEvent(park))
		}
		a.alerted[park.ParkID] = true
		a.log.Info("policypark.alert_recorded", "module", "alerts", "park_id", park.ParkID,
			"operation_id", park.OperationID, "conversation_id", park.ConversationID, "reason", park.Reason, "state", park.State,
			"rule_found", reached, "measure", stop.Measure, "policy_id", stop.PolicyID)
	}
	for id := range a.alerted {
		if seen[id] {
			continue
		}
		a.store.Retire(policyParkAlertID(id))
		delete(a.alerted, id)
		a.log.Info("policypark.alert_retired", "module", "alerts", "park_id", id, "cause", "park_no_longer_active")
	}
}
