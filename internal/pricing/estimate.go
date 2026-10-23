package pricing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Estimate(ctx context.Context, request seam.PricingEstimateRequest) (seam.PricingEstimate, error) {
	if err := validEstimateRequest(request); err != nil {
		return seam.PricingEstimate{}, err
	}
	if request.PricingSnapshotID != "" {
		snapshot, err := s.Snapshot(ctx, request.PricingSnapshotID)
		if err != nil {
			return seam.PricingEstimate{}, err
		}
		if snapshot.VendorID != request.VendorID {
			return seam.PricingEstimate{}, fmt.Errorf("pricing: selected snapshot vendor differs from estimate")
		}
		return s.saveEstimate(ctx, request, &snapshot, "", false, "")
	}
	if prior, found, err := s.existingForMeasurement(ctx, request); err != nil || found {
		return prior, err
	}
	snapshot, err := s.latestSnapshot(ctx, request.VendorID)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	return s.saveEstimate(ctx, request, snapshot, "", false, "")
}

func (s *Store) Recalculate(ctx context.Context, estimateID, snapshotID seam.OpaqueID) (seam.PricingEstimate, error) {
	return s.recalculate(ctx, estimateID, snapshotID, false)
}

// RecalculateIfAbsent links one newly available snapshot to the exact prior
// estimate at most once. It is used by ordinary refresh, never by an explicit
// operator recalculation.
func (s *Store) RecalculateIfAbsent(ctx context.Context, estimateID, snapshotID seam.OpaqueID) (seam.PricingEstimate, error) {
	return s.recalculate(ctx, estimateID, snapshotID, true)
}

func (s *Store) recalculate(ctx context.Context, estimateID, snapshotID seam.OpaqueID, once bool) (seam.PricingEstimate, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	var raw string
	err = tx.QueryRow(ctx, `SELECT request_json FROM pricing_estimates WHERE estimate_id=?`, string(estimateID)).Scan(&raw)
	_ = tx.Close()
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	var request seam.PricingEstimateRequest
	if err = json.Unmarshal([]byte(raw), &request); err != nil {
		return seam.PricingEstimate{}, fmt.Errorf("pricing: stored estimate request invalid")
	}
	// Older valuation attempts may have persisted the canonical provider-vendor
	// identity here. Normalize only this exact supported ID mapping for the new
	// linked estimate; the retained original request/result remain untouched.
	if sourceVendor, ok := seam.PricingSourceVendorID(request.VendorID); ok {
		request.VendorID = sourceVendor
	}
	snapshot, err := s.Snapshot(ctx, snapshotID)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	if snapshot.VendorID != request.VendorID {
		return seam.PricingEstimate{}, fmt.Errorf("pricing: selected snapshot vendor differs from estimate")
	}
	completeAnthropicModelIdentity(&request, snapshot)
	if once {
		if current, found, readErr := s.recalculationFor(ctx, estimateID, snapshotID); readErr != nil || found {
			return current, readErr
		}
	}
	request.PricingSnapshotID = snapshotID
	key := ""
	if once {
		key = refreshRecalculationKey(estimateID, snapshotID)
	}
	return s.saveEstimate(ctx, request, &snapshot, estimateID, true, key)
}

func (s *Store) EstimateByID(ctx context.Context, id seam.OpaqueID) (seam.PricingEstimate, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	defer tx.Close()
	var raw string
	err = tx.QueryRow(ctx, `SELECT result_json FROM pricing_estimates WHERE estimate_id=?`, string(id)).Scan(&raw)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	var result seam.PricingEstimate
	if err = json.Unmarshal([]byte(raw), &result); err != nil {
		return seam.PricingEstimate{}, fmt.Errorf("pricing: stored estimate invalid")
	}
	return result, nil
}

func (s *Store) EstimatesByAttemptIDs(ctx context.Context, ids []seam.OpaqueID) ([]seam.PricingEstimate, error) {
	if len(ids) == 0 {
		return []seam.PricingEstimate{}, nil
	}
	result := make([]seam.PricingEstimate, 0)
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		placeholders, args := idPlaceholders(ids[start:end])
		tx, err := s.ledger.BeginRead(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, `SELECT result_json FROM pricing_estimates WHERE attempt_id IN (`+placeholders+`) ORDER BY calculated_at,estimate_id`, args...)
		if err != nil {
			_ = tx.Close()
			return nil, err
		}
		for rows.Next() {
			var raw string
			var item seam.PricingEstimate
			if err = rows.Scan(&raw); err != nil {
				_ = rows.Close()
				_ = tx.Close()
				return nil, err
			}
			if err = json.Unmarshal([]byte(raw), &item); err != nil {
				_ = rows.Close()
				_ = tx.Close()
				return nil, fmt.Errorf("pricing: stored estimate invalid")
			}
			result = append(result, item)
		}
		rowErr := rows.Err()
		_ = rows.Close()
		_ = tx.Close()
		if rowErr != nil {
			return nil, rowErr
		}
	}
	return result, nil
}

func idPlaceholders(ids []seam.OpaqueID) (string, []any) {
	marks := ""
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if marks != "" {
			marks += ","
		}
		marks += "?"
		args = append(args, string(id))
	}
	if marks == "" {
		marks = "NULL"
	}
	return marks, args
}

func validEstimateRequest(request seam.PricingEstimateRequest) error {
	if request.AttemptID == "" || request.AccountID == "" || request.RouteInstanceID == "" || request.VendorID == "" {
		return fmt.Errorf("pricing: exact attempt, account, route and vendor attribution required")
	}
	if request.Kind != seam.PricingAPIEquivalent && request.Kind != seam.PricingEstimatedAPI {
		return fmt.Errorf("pricing: unsupported estimate kind")
	}
	return nil
}

func (s *Store) saveEstimate(ctx context.Context, request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot, original seam.OpaqueID, explicitRecalculation bool, refreshKey string) (seam.PricingEstimate, error) {
	if request.MeasurementFingerprint != "" && !explicitRecalculation {
		if prior, found, err := s.existingForMeasurement(ctx, request); err != nil || found {
			return prior, err
		}
		if original == "" {
			if previous, err := s.latestEstimateFor(ctx, request.AttemptID, request.Kind); err == nil {
				original = previous.EstimateID
			}
		}
	}
	now := time.Now().UTC()
	calc := calculate(request, snapshot)
	coverage := "unknown"
	if calc.complete {
		coverage = "complete"
	} else if calc.subtotal != nil {
		coverage = "partial"
	}
	amount := (*string)(nil)
	if calc.complete && calc.subtotal != nil {
		amount = calc.subtotal
	}
	result := seam.PricingEstimate{EstimateID: seam.NewOpaqueID(), AttemptID: request.AttemptID, MeasurementFingerprint: request.MeasurementFingerprint, AccountID: request.AccountID,
		RouteInstanceID: request.RouteInstanceID, RouteTypeID: request.RouteTypeID, RouteGeneration: request.RouteGeneration, ExecutionMode: request.ExecutionMode, BillingLaneID: request.BillingLaneID, VendorID: request.VendorID, VendorModelID: request.VendorModelID, UsageModelObservationID: request.UsageModelObservationID, ModelDisplayName: request.ModelDisplayName, ModelObservationID: request.ModelObservationID, ServiceTier: request.ServiceTier, ServiceTierBasis: request.ServiceTierBasis,
		OriginalEstimateID: original, Kind: request.Kind, Amount: amount,
		ValuedSubtotal: calc.subtotal, Currency: calc.currency, Coverage: coverage, MissingCategories: calc.missing,
		CalculationVersion: seam.PricingCalculationV1, CalculatedAt: now, Components: calc.components}
	if snapshot != nil {
		result.SnapshotID = snapshot.SnapshotID
	}
	applyBandReceipt(&result, calc)
	requestJSON, err := json.Marshal(request)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	defer tx.Rollback()
	idempotenceKey := request.MeasurementFingerprint
	if explicitRecalculation {
		idempotenceKey = refreshKey
	}
	_, err = tx.Exec(ctx, `INSERT INTO pricing_estimates(estimate_id,attempt_id,measurement_fingerprint,idempotence_key,account_id,route_instance_id,original_estimate_id,kind,snapshot_id,calculation_version,calculated_at,request_json,result_json) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(result.EstimateID), string(result.AttemptID), request.MeasurementFingerprint, idempotenceKey, string(result.AccountID), string(result.RouteInstanceID), string(original), result.Kind, string(result.SnapshotID), result.CalculationVersion, stamp(now), string(requestJSON), string(resultJSON))
	if err != nil {
		_ = tx.Rollback()
		if refreshKey != "" && snapshot != nil {
			if prior, found, readErr := s.recalculationFor(ctx, original, snapshot.SnapshotID); readErr != nil || found {
				return prior, readErr
			}
		}
		if !explicitRecalculation {
			if prior, found, readErr := s.existingForMeasurement(ctx, request); readErr != nil || found {
				return prior, readErr
			}
		}
		return seam.PricingEstimate{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.PricingEstimate{}, err
	}
	s.logEstimate(result, request, snapshot)
	return result, nil
}

func (s *Store) existingForMeasurement(ctx context.Context, request seam.PricingEstimateRequest) (seam.PricingEstimate, bool, error) {
	if request.MeasurementFingerprint == "" {
		return seam.PricingEstimate{}, false, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingEstimate{}, false, err
	}
	defer tx.Close()
	var raw string
	err = tx.QueryRow(ctx, `SELECT result_json FROM pricing_estimates WHERE attempt_id=? AND idempotence_key=? AND kind=? ORDER BY calculated_at,estimate_id LIMIT 1`, string(request.AttemptID), request.MeasurementFingerprint, request.Kind).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return seam.PricingEstimate{}, false, nil
		}
		return seam.PricingEstimate{}, false, err
	}
	var result seam.PricingEstimate
	if err = json.Unmarshal([]byte(raw), &result); err != nil {
		return seam.PricingEstimate{}, false, fmt.Errorf("pricing: stored estimate invalid")
	}
	return result, true, nil
}

func (s *Store) latestEstimateFor(ctx context.Context, attempt seam.OpaqueID, kind string) (seam.PricingEstimate, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	defer tx.Close()
	var raw string
	err = tx.QueryRow(ctx, `SELECT result_json FROM pricing_estimates WHERE attempt_id=? AND kind=? ORDER BY calculated_at DESC,estimate_id DESC LIMIT 1`, string(attempt), kind).Scan(&raw)
	if err != nil {
		return seam.PricingEstimate{}, err
	}
	var result seam.PricingEstimate
	err = json.Unmarshal([]byte(raw), &result)
	return result, err
}
