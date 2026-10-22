package alerts

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) PrimeDelivery(ctx context.Context) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var initialized int
	if err = tx.QueryRow(ctx, "SELECT initialized FROM alerts_delivery_cursor WHERE singleton=1").Scan(&initialized); err != nil {
		return err
	}
	events, err := s.eventsTx(ctx, tx)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, event := range events {
		if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO alerts_deliveries(event_id,channel,state,attempts,last_error,created_at) VALUES(?,?,?,?,?,?)`, event.ID, seam.AlertOSToast, "skipped_startup", 0, "", now); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, "UPDATE alerts_delivery_cursor SET initialized=1,updated_at=? WHERE singleton=1", now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeliveryState(ctx context.Context, eventID string, channel seam.AlertChannel) (string, bool, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return "", false, err
	}
	defer tx.Close()
	var state string
	err = tx.QueryRow(ctx, "SELECT state FROM alerts_deliveries WHERE event_id=? AND channel=?", eventID, channel).Scan(&state)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return state, err == nil, err
}

func (s *Store) PreferenceEnabled(ctx context.Context, kind seam.AlertEventKind, channel seam.AlertChannel) (bool, error) {
	prefs, err := s.Preferences(ctx)
	if err != nil {
		return false, err
	}
	for _, preference := range prefs {
		if preference.EventKind == kind && preference.Channel == channel {
			return preference.Enabled, nil
		}
	}
	return false, fmt.Errorf("alerts: preference missing")
}

func (s *Store) RecordDelivery(ctx context.Context, eventID string, channel seam.AlertChannel, state, lastError string) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var delivered any
	if state == "delivered" {
		delivered = now
	}
	attempts := 0
	if state == "failed" {
		attempts = 1
	}
	_, err = tx.Exec(ctx, `INSERT INTO alerts_deliveries(event_id,channel,state,attempts,last_error,created_at,delivered_at) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(event_id,channel) DO UPDATE SET state=excluded.state,attempts=alerts_deliveries.attempts+CASE WHEN excluded.state='failed' THEN 1 ELSE 0 END,last_error=excluded.last_error,delivered_at=excluded.delivered_at`, eventID, channel, state, attempts, lastError, now, delivered)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) eventsTx(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
	Query(context.Context, string, ...any) (*sql.Rows, error)
}) ([]seam.AlertEvent, error) {
	rows, err := tx.Query(ctx, `WITH alert_events(id,hold_id,run_id,task_id,attempt_id,reason,observed_at,hold_generation,sort_ns) AS (
SELECT 'dag-log:'||run_id||':'||sequence,'',run_id,task_id,attempt_id,reason,created_at,0,CAST(strftime('%s',created_at) AS INTEGER)*1000000000 FROM dag_logs WHERE event='task_held'
UNION ALL SELECT 'hold:'||hold_id,hold_id,run_id,task_id,attempt_id,'operator_wait',created_at,1,CAST(strftime('%s',created_at) AS INTEGER)*1000000000 FROM dag_holds
UNION ALL SELECT 'attempt:'||a.attempt_id,'',a.run_id,a.task_id,a.attempt_id,a.reason,COALESCE((SELECT l.created_at FROM dag_logs l WHERE l.attempt_id=a.attempt_id AND l.event='attempt_reconciled' ORDER BY l.sequence DESC LIMIT 1),''),0,CASE WHEN (SELECT l.created_at FROM dag_logs l WHERE l.attempt_id=a.attempt_id AND l.event='attempt_reconciled' ORDER BY l.sequence DESC LIMIT 1)<>'' THEN CAST(strftime('%s',(SELECT l.created_at FROM dag_logs l WHERE l.attempt_id=a.attempt_id AND l.event='attempt_reconciled' ORDER BY l.sequence DESC LIMIT 1)) AS INTEGER)*1000000000 END FROM dag_attempts a WHERE a.state='failed'
UNION ALL SELECT 'run:'||run_id,'',run_id,'','',state,'',0,NULL FROM dag_runs WHERE state='completed'
UNION ALL SELECT 'policy:'||decision_id,'','','',attempt_id, 'request_limit_reached',datetime(created_ns/1000000000,'unixepoch'),0,created_ns FROM usage_policy_decisions WHERE outcome='held' AND request_limit IS NOT NULL
)
SELECT id,hold_id,run_id,task_id,attempt_id,reason,observed_at,hold_generation FROM alert_events ORDER BY sort_ns DESC,observed_at DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.AlertEvent{}
	for rows.Next() {
		var id, holdID, run, task, attempt, reason, created string
		var holdGeneration int64
		if err = rows.Scan(&id, &holdID, &run, &task, &attempt, &reason, &created, &holdGeneration); err != nil {
			return nil, err
		}
		kind := seam.AlertTaskHolding
		switch {
		case len(id) > 6 && id[:6] == "policy":
			kind = seam.AlertCeilingReached
		case len(id) > 7 && id[:7] == "attempt":
			kind = seam.AlertTaskFailed
		case len(id) > 3 && id[:3] == "run":
			kind = seam.AlertDAGComplete
		}
		out = append(out, seam.AlertEvent{ID: id, HoldID: holdID, HoldGeneration: holdGeneration, EventKind: kind, Source: "ledger", RunID: run, TaskID: task, AttemptID: attempt, Reason: reason, ObservedAt: created})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	parks, parkedAttempts, err := s.policyParkEventsTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	filtered := out[:0]
	for _, event := range out {
		if event.EventKind == seam.AlertCeilingReached && event.AttemptID != "" && parkedAttempts[event.AttemptID] {
			continue
		}
		filtered = append(filtered, event)
	}
	return append(filtered, parks...), nil
}
