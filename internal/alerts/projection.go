package alerts

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type projectionQuery interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
	QueryRow(context.Context, string, ...any) *sql.Row
}

type alertProjection struct {
	Revision    uint64
	Preferences []seam.AlertPreference
	Events      []seam.AlertEvent
	Badge       seam.AlertBadgeObservation
}

// ReadProjection keeps preference revision, preference rows, retained events,
// and the current hold observation on one ledger snapshot.
func (s *Store) ReadProjection(ctx context.Context) (alertProjection, error) {
	if s == nil || s.ledger == nil {
		return alertProjection{}, fmt.Errorf("alerts: projection authority unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return alertProjection{}, err
	}
	defer tx.Close()
	var out alertProjection
	if err = tx.QueryRow(ctx, "SELECT revision FROM alerts_meta WHERE singleton=1").Scan(&out.Revision); err != nil {
		return out, err
	}
	if out.Preferences, err = preferencesTx(ctx, tx); err != nil {
		return out, err
	}
	if out.Events, err = s.eventsTx(ctx, tx); err != nil {
		return out, err
	}
	if err = readDiscordReceiptsTx(ctx, tx, out.Events); err != nil {
		return out, err
	}
	out.Badge = badgeTx(ctx, tx, out.Preferences, out.Events)
	return out, nil
}

func readDiscordReceiptsTx(ctx context.Context, q projectionQuery, events []seam.AlertEvent) error {
	rows, err := q.Query(ctx, `SELECT event_id,state,last_error,updated_at FROM alerts_discord_delivery_pins`)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := make(map[string]seam.AlertDeliveryReceipt, len(events))
	for rows.Next() {
		var id, state, reason, observed string
		if err = rows.Scan(&id, &state, &reason, &observed); err != nil {
			return err
		}
		byID[id] = seam.AlertDeliveryReceipt{State: state, Reason: reason, ObservedAt: observed}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i := range events {
		if receipt, ok := byID[events[i].ID]; ok {
			events[i].DiscordDelivery = &receipt
		}
	}
	return nil
}

func preferencesTx(ctx context.Context, q projectionQuery) ([]seam.AlertPreference, error) {
	rows, err := q.Query(ctx, `SELECT event_kind,channel,enabled FROM alerts_preferences`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	out := make([]seam.AlertPreference, 0, len(seam.AlertEventKinds)*len(seam.AlertChannels))
	for rows.Next() {
		var p seam.AlertPreference
		var enabled int
		if err = rows.Scan(&p.EventKind, &p.Channel, &enabled); err != nil {
			return nil, err
		}
		p.Enabled = enabled != 0
		out = append(out, p)
		seen[string(p.EventKind)+"/"+string(p.Channel)] = true
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, kind := range seam.AlertEventKinds {
		for _, channel := range seam.AlertChannels {
			if !seen[string(kind)+"/"+string(channel)] {
				out = append(out, seam.AlertPreference{EventKind: kind, Channel: channel, Enabled: defaultEnabled(kind, channel)})
			}
		}
	}
	return out, nil
}

func badgeTx(ctx context.Context, q projectionQuery, preferences []seam.AlertPreference, events []seam.AlertEvent) seam.AlertBadgeObservation {
	out := seam.AlertBadgeObservation{Observed: true}
	if preferenceEnabled(preferences, seam.AlertTaskHolding, seam.AlertBadge) {
		if err := q.QueryRow(ctx, "SELECT COUNT(*) FROM dag_holds WHERE state='open'").Scan(&out.WaitingCount); err != nil {
			return seam.AlertBadgeObservation{Observed: false, Reason: "Current operator holds are unavailable: " + err.Error()}
		}
	} else {
		out.Reason = "The badge preference excludes current task holds."
	}
	if !preferenceEnabled(preferences, seam.AlertCeilingReached, seam.AlertBadge) {
		return out
	}
	for _, event := range events {
		if event.PolicyParkID == "" {
			continue
		}
		var state string
		err := q.QueryRow(ctx, `SELECT state FROM conversation_policy_parks
			WHERE park_id=? AND operation_id=? AND conversation_id=? AND attempt_id=?`,
			event.PolicyParkID, event.OperationID, event.ConversationID, event.AttemptID).Scan(&state)
		if err != nil {
			return seam.AlertBadgeObservation{Observed: false, Reason: "Current policy-park badge state is unavailable: " + err.Error()}
		}
		switch state {
		case "parked", "ready":
			out.WaitingCount++
		case "resuming", "cancel_requested":
			// These active records are being acted on and are not an actionable badge hold.
		default:
			return seam.AlertBadgeObservation{Observed: false, Reason: "A retained policy-park badge source is malformed."}
		}
	}
	return out
}

func preferenceEnabled(preferences []seam.AlertPreference, kind seam.AlertEventKind, channel seam.AlertChannel) bool {
	for _, preference := range preferences {
		if preference.EventKind == kind && preference.Channel == channel {
			return preference.Enabled
		}
	}
	return false
}

var _ projectionQuery = (*ledger.ReadTx)(nil)
