package pricing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) refresh(ctx context.Context, vendor string) (seam.PricingRefreshReply, error) {
	source, ok := s.source(vendor)
	if !ok {
		return seam.PricingRefreshReply{}, fmt.Errorf("pricing: unsupported vendor")
	}
	observed := time.Now().UTC()
	observationID := seam.NewOpaqueID()
	body, hash, err := fetchPage(ctx, s.client, source)
	if err != nil {
		return s.recordFailure(ctx, vendor, source, observed, observationID, "fetch_failed", err.Error(), "")
	}
	supplement := s.fetchSupplement(ctx, vendor)
	page, err := parseSource(ctx, vendor, body, supplement, s.inventory)
	if err != nil {
		attrs := append([]any{"module", "pricing", "operation_id", string(observationID), "vendor_id", vendor,
			"parser_version", parserVersion, "failure_cause", err.Error()}, scanAnchors(vendor, body)...)
		s.log.Warn("published pricing parse anchors", attrs...)
		return s.recordFailure(ctx, vendor, source, observed, observationID, "parse_failed", err.Error(), hash)
	}
	if hash == "" {
		sum := sha256.Sum256(body)
		hash = hex.EncodeToString(sum[:])
	}
	snapshot := seam.PricingSnapshot{SnapshotID: seam.NewOpaqueID(), VendorID: vendor,
		SourceURL: source, ContentSHA256: hash, ObservedAt: observed, EffectiveDate: page.effectiveDate,
		ParserVersion: parserVersion, CalculationVersion: seam.PricingCalculationV1,
		Currency: page.currency, Rates: make([]seam.PricingRate, 0, len(page.rates))}
	for _, item := range page.rates {
		snapshot.Rates = append(snapshot.Rates, item.rate)
	}
	status := seam.PricingStatus{ObservationID: observationID, VendorID: vendor, SourceURL: source, State: "available",
		LastObservedAt: &observed, LastSuccessAt: &observed, EffectiveDate: page.effectiveDate,
		ContentSHA256: hash, ParserVersion: parserVersion, SnapshotID: snapshot.SnapshotID}
	if err = s.saveSnapshot(ctx, snapshot, status); err != nil {
		return seam.PricingRefreshReply{}, err
	}
	s.log.Info("published pricing source refreshed", append([]any{"module", "pricing", "operation_id", string(observationID),
		"vendor_id", vendor, "state", status.State, "snapshot_id", string(snapshot.SnapshotID),
		"parser_version", parserVersion, "rate_count", len(snapshot.Rates), "content_sha256", hash,
		"inventory_authority", page.identityMapping.Authority,
		"inventory_error_cause", page.identityMapping.ErrorCause,
		"identity_count", page.identityMapping.IdentityCount,
		"mapped_rate_count", page.identityMapping.MappedRateCount,
		"unmapped_rate_count", page.identityMapping.UnmappedCount}, bandAttrs(vendor, page.bands)...)...)
	if vendor == "ollama" {
		s.log.Info("pricing.source.observed", "receipt", true, "module", "pricing", "operation_id", string(observationID),
			"decision", "snapshot_saved", "cause", "published_pricing_table_parsed", "vendor_id", vendor,
			"rows_parsed", page.ollama.Rows, "models_parsed", page.ollama.Models,
			"off_peak_rows", page.ollama.OffPeakRows, "off_peak_window", page.ollama.OffPeakWindow,
			"snapshot_id", string(snapshot.SnapshotID))
	}
	s.logBandWarnings(string(observationID), vendor, page.bands)
	s.logMappingDebug(string(observationID), vendor, page.identityMapping)
	return seam.PricingRefreshReply{Status: status, Snapshot: &snapshot}, nil
}

func (s *Store) recordFailure(ctx context.Context, vendor, source string, at time.Time, observationID seam.OpaqueID, code, cause, hash string) (seam.PricingRefreshReply, error) {
	status := seam.PricingStatus{ObservationID: observationID, VendorID: vendor, SourceURL: source, State: "refresh_failed",
		LastObservedAt: &at, ContentSHA256: hash, ParserVersion: parserVersion,
		FailureCode: code, FailureCause: cause}
	old, _ := s.latestSnapshot(ctx, vendor)
	if old != nil {
		status.LastSuccessAt = &old.ObservedAt
		status.EffectiveDate = old.EffectiveDate
		status.SnapshotID = old.SnapshotID
	}
	if err := s.saveFailure(ctx, status); err != nil {
		return seam.PricingRefreshReply{}, err
	}
	s.log.Warn("published pricing source refresh failed", "module", "pricing", "operation_id", string(observationID),
		"vendor_id", vendor, "failure_code", code, "failure_cause", cause, "content_sha256", hash,
		"last_good_snapshot_id", string(status.SnapshotID))
	return seam.PricingRefreshReply{Status: status, Snapshot: old}, nil
}

func (s *Store) saveSnapshot(ctx context.Context, snapshot seam.PricingSnapshot, status seam.PricingStatus) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, `INSERT INTO pricing_snapshots(snapshot_id,vendor_id,source_url,content_sha256,observed_at,effective_date,parser_version,calculation_version,currency) VALUES(?,?,?,?,?,?,?,?,?)`, string(snapshot.SnapshotID), snapshot.VendorID, snapshot.SourceURL, snapshot.ContentSHA256, stamp(snapshot.ObservedAt), snapshot.EffectiveDate, snapshot.ParserVersion, snapshot.CalculationVersion, snapshot.Currency); err != nil {
		return err
	}
	for i, rate := range snapshot.Rates {
		raw, e := json.Marshal(rate)
		if e != nil {
			return e
		}
		if _, err = tx.Exec(ctx, `INSERT INTO pricing_rates(snapshot_id,ordinal,rate_json) VALUES(?,?,?)`, string(snapshot.SnapshotID), i, string(raw)); err != nil {
			return err
		}
	}
	if err = insertObservation(ctx, tx, status); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) saveFailure(ctx context.Context, status seam.PricingStatus) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = insertObservation(ctx, tx, status); err != nil {
		return err
	}
	return tx.Commit()
}

func insertObservation(ctx context.Context, tx *ledger.WriteTx, status seam.PricingStatus) error {
	if status.ObservationID == "" {
		status.ObservationID = seam.NewOpaqueID()
	}
	_, err := tx.Exec(ctx, `INSERT INTO pricing_source_observations(fetch_id,vendor_id,source_url,observed_at,state,content_sha256,parser_version,effective_date,snapshot_id,failure_code,failure_cause) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		string(status.ObservationID), status.VendorID, status.SourceURL, stamp(*status.LastObservedAt), status.State,
		status.ContentSHA256, status.ParserVersion, status.EffectiveDate, string(status.SnapshotID), status.FailureCode, status.FailureCause)
	return err
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
