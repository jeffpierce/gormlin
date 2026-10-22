package usage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (s *Store) Observe(ctx context.Context, id seam.OpaqueID, o seam.UsageObservation) error {
	return s.observe(ctx, id, o, false)
}

func (s *Store) observe(ctx context.Context, id seam.OpaqueID, o seam.UsageObservation, late bool) error {
	if o.Source == "" || (o.Scope != "request_cumulative" && o.Scope != "thread_cumulative") {
		return errors.New("usage source/scope invalid")
	}
	if err := validateCounters(o.Counters); err != nil {
		return err
	}
	if o.Last != nil {
		if err := validateCounters(*o.Last); err != nil {
			return err
		}
	}
	raw, err := numericFacts(o.RawFacts)
	if err != nil {
		return err
	}
	o.RawFacts = raw
	if o.ObservedAt.IsZero() {
		o.ObservedAt = time.Now().UTC()
	}
	key, err := observationKey(o)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := loadView(ctx, tx, id)
	if err != nil {
		return err
	}
	if v.EffectAt == nil {
		return errors.New("usage observation before effect reservation")
	}
	if late {
		if err := validateLateObservation(v, o); err != nil {
			return err
		}
	}
	if v.FinishedAt != nil {
		if late {
			return s.retainLate(ctx, tx, v, o, key)
		}
		return errors.New("usage observation after finalized attempt")
	}
	if o.ProviderSession != nil && v.ProviderSession != nil && (o.ProviderSession.ProviderSessionID != v.ProviderSession.ProviderSessionID || (v.ProviderSession.ProviderTurnID != "" && o.ProviderSession.ProviderTurnID != "" && o.ProviderSession.ProviderTurnID != v.ProviderSession.ProviderTurnID)) {
		return errors.New("usage provider session mismatch")
	}
	var existing string
	err = tx.QueryRow(ctx, `SELECT event_id FROM usage_observations WHERE attempt_id=? AND event_key=?`, string(id), key).Scan(&existing)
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
	if _, err = tx.Exec(ctx, `INSERT INTO usage_observations VALUES(?,?,?,?,?)`, string(event), string(id), key, o.ObservedAt.UnixNano(), string(encoded)); err != nil {
		return err
	}
	v.Coverage = "partial"
	v.Reason = o.Reason
	if o.Scope == "thread_cumulative" {
		var baseline, previous sql.NullString
		if err = tx.QueryRow(ctx, `SELECT baseline_json,cumulative_json FROM usage_attempts WHERE attempt_id=?`, string(id)).Scan(&baseline, &previous); err != nil {
			return err
		}
		var before seam.UsageCounters
		if previous.Valid {
			if err = json.Unmarshal([]byte(previous.String), &before); err != nil {
				return err
			}
		}
		cumulative := mergeCounters(before, o.Counters)
		reset := !monotonic(before, o.Counters)
		if baseline.Valid {
			var base seam.UsageCounters
			if err = json.Unmarshal([]byte(baseline.String), &base); err != nil {
				return err
			}
			var ok bool
			v.Counters, ok = subtract(cumulative, base)
			reset = reset || !ok
		} else {
			v.Counters = seam.UsageCounters{}
			v.Reason = "native_baseline_unavailable"
		}
		if reset {
			v.Counters = seam.UsageCounters{}
			v.Reason = "native_counter_reset"
			if _, err = tx.Exec(ctx, `UPDATE usage_attempts SET baseline_json=NULL WHERE attempt_id=?`, string(id)); err != nil {
				return err
			}
		}
		total, _ := json.Marshal(cumulative)
		if _, err = tx.Exec(ctx, `UPDATE usage_attempts SET cumulative_json=? WHERE attempt_id=?`, string(total), string(id)); err != nil {
			return err
		}
	} else {
		v.Counters = mergeCounters(v.Counters, o.Counters)
	}
	if !hasCounters(v.Counters) && !hasCounters(o.Counters) && (o.Last == nil || !hasCounters(*o.Last)) {
		v.Coverage = "unknown"
	}
	v.EvidenceCount++
	if v.FirstEvidenceID == "" {
		v.FirstEvidenceID = event
	}
	v.LatestEvidenceID = event
	v.LastSource = o.Source
	v.LastObservedAt = &o.ObservedAt
	v.LastObservationID = event
	v.UsageEvidenceClass = o.EvidenceClass
	v.LastObservation = &o
	if o.ProviderSession != nil {
		v.ProviderSession = o.ProviderSession
	}
	if o.ProviderRequestID != "" {
		v.ProviderRequestID = o.ProviderRequestID
	}
	if err = saveView(ctx, tx, v); err != nil {
		return err
	}
	if err = bump(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.log.Info("usage: evidence retained", "module", "usage", "operation_id", v.Attribution.OperationID, "attempt_id", id, "event_id", event, "source", o.Source, "scope", o.Scope, "coverage", v.Coverage, "service_tier_observed", o.ObservedServiceTier != "", "service_tier", o.ObservedServiceTier, "reason", v.Reason)
	s.notifyAttemptChange(ctx, id)
	return nil
}

func observationKey(o seam.UsageObservation) (string, error) {
	fingerprint := o
	fingerprint.ObservedAt = time.Time{}
	if fingerprint.ProviderSession != nil {
		session := *fingerprint.ProviderSession
		session.StandingInstructions = nil
		fingerprint.ProviderSession = &session
	}
	encoded, err := json.Marshal(fingerprint)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}
