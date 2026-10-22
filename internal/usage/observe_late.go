package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ObserveLate retains a qualified native thread snapshot after terminal
// publication without reopening the attempt's accounting projection.
func (s *Store) ObserveLate(ctx context.Context, id seam.OpaqueID, o seam.UsageObservation) error {
	return s.observe(ctx, id, o, true)
}

func validateLateObservation(v seam.UsageAttemptView, o seam.UsageObservation) error {
	if o.Scope != "thread_cumulative" {
		return errors.New("late usage scope is not native cumulative")
	}
	if v.Attribution.Historical {
		return errors.New("late usage cannot attach to historical attempt")
	}
	if v.NoEffectQualified {
		return errors.New("late usage cannot attach to no-effect attempt")
	}
	if o.ProviderSession == nil || o.ProviderSession.ProviderSessionID == "" || o.ProviderSession.ProviderTurnID == "" {
		return errors.New("late usage provider session/turn incomplete")
	}
	if v.ProviderSession == nil || v.ProviderSession.ProviderSessionID == "" || v.ProviderSession.ProviderTurnID == "" {
		return errors.New("late usage stored session/turn incomplete")
	}
	if o.ProviderSession.ProviderSessionID != v.ProviderSession.ProviderSessionID || o.ProviderSession.ProviderTurnID != v.ProviderSession.ProviderTurnID {
		return errors.New("late usage provider session/turn mismatch")
	}
	return nil
}

func (s *Store) retainLate(ctx context.Context, tx *ledger.WriteTx, v seam.UsageAttemptView, o seam.UsageObservation, key string) error {
	var existing string
	err := tx.QueryRow(ctx, `SELECT event_id FROM usage_observations WHERE attempt_id=? AND event_key=?`, string(v.Attribution.AttemptID), key).Scan(&existing)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	event := seam.NewOpaqueID()
	encoded, err := json.Marshal(o)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO usage_observations VALUES(?,?,?,?,?)`, string(event), string(v.Attribution.AttemptID), key, o.ObservedAt.UnixNano(), string(encoded)); err != nil {
		return err
	}
	v.EvidenceCount++
	if v.FirstEvidenceID == "" {
		v.FirstEvidenceID = event
	}
	v.LatestEvidenceID = event
	if promoteLateObservation(v, o) {
		v.LastObservationID = event
		v.LastSource = o.Source
		v.LastObservedAt = &o.ObservedAt
		v.UsageEvidenceClass = o.EvidenceClass
		v.LastObservation = &o
		if v.Coverage != "complete" {
			v.Coverage = "partial"
		}
	}
	v.Reason = "late_native_usage_retained"
	if err = saveView(ctx, tx, v); err != nil {
		return err
	}
	if err = bump(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.log.Info("usage: late native evidence retained", "module", "usage", "operation_id", v.Attribution.OperationID, "attempt_id", v.Attribution.AttemptID, "event_id", event, "source", o.Source, "scope", o.Scope, "coverage", v.Coverage, "reason", v.Reason)
	s.notifyAttemptChange(ctx, v.Attribution.AttemptID)
	return nil
}

// A late event stays in the evidence log even if it cannot become the latest
// request observation. The projection advances only for a complete, newer
// snapshot of the same native turn with nondecreasing thread counters.
func promoteLateObservation(v seam.UsageAttemptView, next seam.UsageObservation) bool {
	if !next.Complete || next.ProviderSession == nil || next.ProviderSession.ProviderSessionID == "" ||
		next.ProviderSession.ProviderTurnID == "" || next.ObservedAt.IsZero() {
		return false
	}
	previous := v.LastObservation
	if previous == nil {
		return true
	}
	if previous.Scope != next.Scope || previous.Source != next.Source ||
		previous.ProviderSession == nil ||
		previous.ProviderSession.ProviderSessionID != next.ProviderSession.ProviderSessionID ||
		previous.ProviderSession.ProviderTurnID != next.ProviderSession.ProviderTurnID ||
		previous.ObservedAt.After(next.ObservedAt) || !monotonic(previous.Counters, next.Counters) {
		return false
	}
	return true
}

var _ seam.LateUsageWriter = (*Store)(nil)
