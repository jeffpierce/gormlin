package alerts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) PrimeChannelDelivery(ctx context.Context, channel seam.AlertChannel) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	events, err := s.eventsTx(ctx, tx)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, event := range events {
		if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO alerts_deliveries(event_id,channel,state,attempts,last_error,created_at) VALUES(?,?,?,0,'',?)`, event.ID, channel, "skipped_startup", now); err != nil {
			return err
		}
		if channel == seam.AlertDiscord {
			if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO alerts_discord_delivery_pins(event_id,integration_id,bot_id,operator_id,dm_channel_id,binding_revision,config_revision,state,last_error,updated_at) VALUES(?,'','','','',0,0,'skipped_startup','',?)`, event.ID, now); err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return nil
}

func (s *Store) RecoverDiscordNotificationAttempts(ctx context.Context) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `UPDATE alerts_discord_delivery_attempts SET state='uncertain',cause='Host restarted while the Discord notification outcome was unresolved.',finished_at=? WHERE state='sending'`, now); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE alerts_discord_delivery_pins SET state='uncertain',last_error='Host restarted while the Discord notification outcome was unresolved.',updated_at=? WHERE state='sending'`, now); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE alerts_deliveries SET state='failed',last_error='Discord notification outcome is uncertain after host restart.' WHERE channel='discord' AND event_id IN(SELECT event_id FROM alerts_discord_delivery_pins WHERE state='uncertain') AND state='pending'`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) PinDiscordNotification(ctx context.Context, eventID string, destination seam.DiscordDestination) (seam.DiscordDestination, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.DiscordDestination{}, err
	}
	defer tx.Rollback()
	var saved seam.DiscordDestination
	var state string
	err = tx.QueryRow(ctx, `SELECT integration_id,bot_id,operator_id,dm_channel_id,binding_revision,config_revision,state FROM alerts_discord_delivery_pins WHERE event_id=?`, eventID).Scan(
		&saved.IntegrationID, &saved.BotID, &saved.OperatorID, &saved.DMChannelID, &saved.BindingRev, &saved.ConfigRev, &state)
	if errors.Is(err, sql.ErrNoRows) {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		_, err = tx.Exec(ctx, `INSERT INTO alerts_discord_delivery_pins(event_id,integration_id,bot_id,operator_id,dm_channel_id,binding_revision,config_revision,state,last_error,updated_at) VALUES(?,?,?,?,?,?,?,'pending','',?)`, eventID, destination.IntegrationID, destination.BotID, destination.OperatorID, destination.DMChannelID, destination.BindingRev, destination.ConfigRev, now)
		saved = destination
	} else if err == nil && state == "pending" && saved.BotID == "" && destination.BotID != "" && sameAlertDestination(saved, destination) {
		saved.BotID = destination.BotID
		_, err = tx.Exec(ctx, `UPDATE alerts_discord_delivery_pins SET bot_id=?,updated_at=? WHERE event_id=? AND state='pending' AND bot_id=''`, saved.BotID, time.Now().UTC().Format(time.RFC3339Nano), eventID)
	}
	if err != nil {
		return seam.DiscordDestination{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.DiscordDestination{}, err
	}
	return saved, nil
}

func (s *Store) MarkDiscordNotification(ctx context.Context, eventID string, destination seam.DiscordDestination, state, cause string) error {
	if state != "skipped_disabled" {
		return fmt.Errorf("alerts: invalid Discord notification state %q", state)
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT OR IGNORE INTO alerts_discord_delivery_pins(event_id,integration_id,bot_id,operator_id,dm_channel_id,binding_revision,config_revision,state,last_error,updated_at) VALUES(?,?,?,?,?,?,?,'skipped_disabled',?,?)`, eventID, destination.IntegrationID, destination.BotID, destination.OperatorID, destination.DMChannelID, destination.BindingRev, destination.ConfigRev, cause, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE alerts_discord_delivery_pins SET state='skipped_disabled',last_error=?,updated_at=? WHERE event_id=? AND state='pending'`, cause, now, eventID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) BeginDiscordNotificationAttempt(ctx context.Context, eventID string, destination seam.DiscordDestination, attemptID seam.OpaqueID, credentialGeneration int64) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.Exec(ctx, `UPDATE alerts_discord_delivery_pins SET state='sending',last_error='',updated_at=? WHERE event_id=? AND integration_id=? AND bot_id=? AND operator_id=? AND dm_channel_id=? AND binding_revision=? AND config_revision=? AND state='pending'`, now, eventID, destination.IntegrationID, destination.BotID, destination.OperatorID, destination.DMChannelID, destination.BindingRev, destination.ConfigRev)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return errors.New("alerts: Discord notification destination is no longer the retained pending destination")
	}
	_, err = tx.Exec(ctx, `INSERT INTO alerts_discord_delivery_attempts(event_id,attempt_id,state,config_revision,credential_generation,started_at) VALUES(?,?,'sending',?,?,?)`, eventID, string(attemptID), destination.ConfigRev, credentialGeneration, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE alerts_deliveries SET state='pending',attempts=attempts+1,last_error='' WHERE event_id=? AND channel='discord'`, eventID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DiscordNotificationCanAttempt(ctx context.Context, eventID string) bool {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return false
	}
	defer tx.Close()
	var next string
	err = tx.QueryRow(ctx, `SELECT next_attempt_at FROM alerts_discord_delivery_pins WHERE event_id=? AND state='pending'`, eventID).Scan(&next)
	if err != nil {
		return false
	}
	if next == "" {
		return true
	}
	due, err := time.Parse(time.RFC3339Nano, next)
	return err == nil && !time.Now().UTC().Before(due)
}

func (s *Store) NoteDiscordNotification(ctx context.Context, eventID, cause string) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `UPDATE alerts_discord_delivery_pins SET last_error=?,updated_at=? WHERE event_id=? AND state='pending'`, cause, time.Now().UTC().Format(time.RFC3339Nano), eventID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinishDiscordNotificationAttempt(ctx context.Context, eventID string, attemptID seam.OpaqueID, state, remoteID, cause string, retryAfter time.Duration) error {
	if state != "delivered" && state != "failed" && state != "uncertain" && state != "pending" {
		return fmt.Errorf("alerts: invalid Discord notification result %q", state)
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	next := ""
	if state == "pending" {
		if retryAfter <= 0 {
			retryAfter = 2 * time.Second
		}
		next = time.Now().UTC().Add(retryAfter).Format(time.RFC3339Nano)
	}
	_, err = tx.Exec(ctx, `UPDATE alerts_discord_delivery_attempts SET state=?,remote_message_id=?,cause=?,finished_at=? WHERE event_id=? AND attempt_id=? AND state='sending'`, state, remoteID, cause, now, eventID, string(attemptID))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE alerts_discord_delivery_pins SET state=?,remote_message_id=?,last_error=?,next_attempt_at=?,updated_at=? WHERE event_id=? AND state='sending'`, state, remoteID, cause, next, now, eventID)
	if err != nil {
		return err
	}
	baseState := state
	if state == "uncertain" {
		baseState = "failed"
	}
	var delivered any
	if state == "delivered" {
		delivered = now
	}
	_, err = tx.Exec(ctx, `UPDATE alerts_deliveries SET state=?,last_error=?,delivered_at=? WHERE event_id=? AND channel='discord'`, baseState, cause, delivered, eventID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
