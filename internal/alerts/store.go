package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Store struct {
	ledger *ledger.Ledger
	log    *slog.Logger
}

func NewStore(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: l, log: log}
}

func defaultEnabled(kind seam.AlertEventKind, channel seam.AlertChannel) bool {
	if channel == seam.AlertInApp {
		return true
	}
	if channel == seam.AlertBadge {
		return kind != seam.AlertTokenSpike
	}
	if channel == seam.AlertOSToast {
		return kind == seam.AlertTaskHolding || kind == seam.AlertCeilingReached
	}
	return kind == seam.AlertTaskHolding || kind == seam.AlertCeilingReached || kind == seam.AlertTaskFailed || kind == seam.AlertDAGComplete || kind == seam.AlertDAGParked
}
func (s *Store) Preferences(ctx context.Context) ([]seam.AlertPreference, error) {
	if s == nil || s.ledger == nil {
		return nil, fmt.Errorf("alerts: preference authority unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	return preferencesTx(ctx, tx)
}
func (s *Store) Revision(ctx context.Context) (uint64, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Close()
	var rev uint64
	err = tx.QueryRow(ctx, "SELECT revision FROM alerts_meta WHERE singleton=1").Scan(&rev)
	return rev, err
}
func (s *Store) Apply(ctx context.Context, cmd seam.AlertPreferenceCommand) (seam.AlertApplyReceipt, error) {
	if err := preferenceError(cmd.EventKind, cmd.Channel); err != nil {
		return seam.AlertApplyReceipt{}, err
	}
	if s == nil || s.ledger == nil {
		return seam.AlertApplyReceipt{}, fmt.Errorf("alerts: preference authority unavailable")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.AlertApplyReceipt{}, err
	}
	defer tx.Rollback()
	var rev uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM alerts_meta WHERE singleton=1").Scan(&rev); err != nil {
		return seam.AlertApplyReceipt{}, err
	}
	// The caller's revision identifies the view behind its click. It does not
	// gate this exact event/channel assignment: another preference can change
	// while the page is open without making this command unsafe to apply.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `INSERT INTO alerts_preferences(event_kind,channel,enabled,updated_at) VALUES(?,?,?,?) ON CONFLICT(event_kind,channel) DO UPDATE SET enabled=excluded.enabled,updated_at=excluded.updated_at`, cmd.EventKind, cmd.Channel, boolInt(cmd.Enabled), now); err != nil {
		return seam.AlertApplyReceipt{}, err
	}
	result, err := tx.Exec(ctx, "UPDATE alerts_meta SET revision=revision+1 WHERE singleton=1 AND revision=?", rev)
	if err != nil {
		return seam.AlertApplyReceipt{}, err
	}
	affected, rowsErr := result.RowsAffected()
	if rowsErr != nil {
		return seam.AlertApplyReceipt{}, fmt.Errorf("alerts: read preference revision advance: %w", rowsErr)
	}
	if affected != 1 {
		return seam.AlertApplyReceipt{}, fmt.Errorf("alerts: preference revision did not advance: rows=%d", affected)
	}
	rev++
	if err = tx.Commit(); err != nil {
		return seam.AlertApplyReceipt{}, err
	}
	s.log.Info("alerts preference applied", "module", "alerts", "receipt", true, "submitted_revision", cmd.ExpectedRevision, "current_revision", rev-1, "resulting_revision", rev, "event_kind", cmd.EventKind, "channel", cmd.Channel, "enabled", cmd.Enabled)
	return seam.AlertApplyReceipt{ExpectedRevision: cmd.ExpectedRevision, ResultingRevision: rev, Outcome: "applied", Message: "Alert preference saved."}, nil
}
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (s *Store) Events(ctx context.Context) ([]seam.AlertEvent, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	return s.eventsTx(ctx, tx)
}
