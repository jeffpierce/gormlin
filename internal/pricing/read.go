package pricing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Status(ctx context.Context) (seam.PricingStatusReply, error) {
	reply := seam.PricingStatusReply{ObservedAt: time.Now().UTC(), Sources: make([]seam.PricingStatus, 0, 4)}
	for _, vendor := range []string{"openai", "anthropic", "gemini", "ollama"} {
		source, _ := s.source(vendor)
		status := seam.PricingStatus{VendorID: vendor, SourceURL: source, State: "not_observed"}
		tx, err := s.ledger.BeginRead(ctx)
		if err != nil {
			return seam.PricingStatusReply{}, err
		}
		var observation, at, state, hash, parser, effective, snapshot, code, cause string
		err = tx.QueryRow(ctx, `SELECT fetch_id,observed_at,state,content_sha256,parser_version,effective_date,snapshot_id,failure_code,failure_cause FROM pricing_source_observations WHERE vendor_id=? ORDER BY observed_at DESC,fetch_id DESC LIMIT 1`, vendor).Scan(&observation, &at, &state, &hash, &parser, &effective, &snapshot, &code, &cause)
		if err != nil && err != sql.ErrNoRows {
			_ = tx.Close()
			return seam.PricingStatusReply{}, err
		}
		if err == nil {
			parsed, parseErr := time.Parse(time.RFC3339Nano, at)
			if parseErr != nil {
				_ = tx.Close()
				return seam.PricingStatusReply{}, fmt.Errorf("pricing: stored observation time is invalid")
			}
			status.ObservationID = seam.OpaqueID(observation)
			status.LastObservedAt = &parsed
			status.State = state
			status.ContentSHA256 = hash
			status.ParserVersion = parser
			status.EffectiveDate = effective
			status.SnapshotID = seam.OpaqueID(snapshot)
			status.FailureCode = code
			status.FailureCause = cause
		}
		var snap seam.PricingSnapshot
		if latest, latestErr := s.latestSnapshotHeaderTx(ctx, tx, vendor); latestErr == nil {
			snap = latest
			status.LastSuccessAt = &snap.ObservedAt
			if status.SnapshotID == "" {
				status.SnapshotID = snap.SnapshotID
				status.ContentSHA256 = snap.ContentSHA256
				status.ParserVersion = snap.ParserVersion
				status.EffectiveDate = snap.EffectiveDate
			}
		} else if latestErr != sql.ErrNoRows {
			_ = tx.Close()
			return seam.PricingStatusReply{}, latestErr
		}
		_ = tx.Close()
		reply.Sources = append(reply.Sources, status)
	}
	return reply, nil
}

func (s *Store) Snapshot(ctx context.Context, id seam.OpaqueID) (seam.PricingSnapshot, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingSnapshot{}, err
	}
	defer tx.Close()
	var snap seam.PricingSnapshot
	var observed string
	err = tx.QueryRow(ctx, `SELECT snapshot_id,vendor_id,source_url,content_sha256,observed_at,effective_date,parser_version,calculation_version,currency FROM pricing_snapshots WHERE snapshot_id=?`, string(id)).Scan(&snap.SnapshotID, &snap.VendorID, &snap.SourceURL, &snap.ContentSHA256, &observed, &snap.EffectiveDate, &snap.ParserVersion, &snap.CalculationVersion, &snap.Currency)
	if err != nil {
		return seam.PricingSnapshot{}, err
	}
	snap.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
	if err != nil {
		return seam.PricingSnapshot{}, fmt.Errorf("pricing: stored snapshot time invalid")
	}
	return loadRates(ctx, tx, snap)
}

func (s *Store) Snapshots(ctx context.Context, vendor string, limit int) (seam.PricingSnapshotList, error) {
	if _, ok := s.source(vendor); !ok {
		return seam.PricingSnapshotList{}, fmt.Errorf("pricing: unsupported vendor")
	}
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingSnapshotList{}, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT snapshot_id,vendor_id,source_url,content_sha256,observed_at,effective_date,parser_version,calculation_version,currency FROM pricing_snapshots WHERE vendor_id=? ORDER BY observed_at DESC,snapshot_id DESC LIMIT ?`, vendor, limit)
	if err != nil {
		return seam.PricingSnapshotList{}, err
	}
	type snapshotHeader struct {
		item     seam.PricingSnapshot
		observed string
	}
	headers := make([]snapshotHeader, 0)
	for rows.Next() {
		var header snapshotHeader
		if err = rows.Scan(&header.item.SnapshotID, &header.item.VendorID, &header.item.SourceURL, &header.item.ContentSHA256, &header.observed, &header.item.EffectiveDate, &header.item.ParserVersion, &header.item.CalculationVersion, &header.item.Currency); err != nil {
			_ = rows.Close()
			return seam.PricingSnapshotList{}, err
		}
		headers = append(headers, header)
	}
	if err = rows.Err(); err != nil {
		_ = rows.Close()
		return seam.PricingSnapshotList{}, err
	}
	if err = rows.Close(); err != nil {
		return seam.PricingSnapshotList{}, err
	}
	result := seam.PricingSnapshotList{VendorID: vendor, Snapshots: make([]seam.PricingSnapshot, 0, len(headers))}
	for _, header := range headers {
		item := header.item
		item.ObservedAt, err = time.Parse(time.RFC3339Nano, header.observed)
		if err != nil {
			return seam.PricingSnapshotList{}, fmt.Errorf("pricing: stored snapshot time invalid")
		}
		item, err = loadRates(ctx, tx, item)
		if err != nil {
			return seam.PricingSnapshotList{}, err
		}
		result.Snapshots = append(result.Snapshots, item)
	}
	return result, nil
}

func (s *Store) latestSnapshot(ctx context.Context, vendor string) (*seam.PricingSnapshot, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	snap, err := s.latestSnapshotTx(ctx, tx, vendor)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &snap, nil
}

func (s *Store) latestSnapshotTx(ctx context.Context, tx *ledger.ReadTx, vendor string) (seam.PricingSnapshot, error) {
	var snap seam.PricingSnapshot
	var observed string
	err := tx.QueryRow(ctx, `SELECT snapshot_id,vendor_id,source_url,content_sha256,observed_at,effective_date,parser_version,calculation_version,currency FROM pricing_snapshots WHERE vendor_id=? ORDER BY observed_at DESC,snapshot_id DESC LIMIT 1`, vendor).Scan(&snap.SnapshotID, &snap.VendorID, &snap.SourceURL, &snap.ContentSHA256, &observed, &snap.EffectiveDate, &snap.ParserVersion, &snap.CalculationVersion, &snap.Currency)
	if err != nil {
		return seam.PricingSnapshot{}, err
	}
	snap.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
	if err != nil {
		return seam.PricingSnapshot{}, fmt.Errorf("pricing: stored snapshot time invalid")
	}
	return loadRates(ctx, tx, snap)
}

func loadRates(ctx context.Context, tx *ledger.ReadTx, snap seam.PricingSnapshot) (seam.PricingSnapshot, error) {
	rows, err := tx.Query(ctx, `SELECT rate_json FROM pricing_rates WHERE snapshot_id=? ORDER BY ordinal`, string(snap.SnapshotID))
	if err != nil {
		return seam.PricingSnapshot{}, err
	}
	defer rows.Close()
	snap.Rates = make([]seam.PricingRate, 0)
	for rows.Next() {
		var raw string
		var rate seam.PricingRate
		if err = rows.Scan(&raw); err != nil {
			return seam.PricingSnapshot{}, err
		}
		if err = json.Unmarshal([]byte(raw), &rate); err != nil {
			return seam.PricingSnapshot{}, fmt.Errorf("pricing: stored rate invalid")
		}
		snap.Rates = append(snap.Rates, rate)
	}
	return snap, rows.Err()
}
