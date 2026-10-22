package pricing

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecalculateIfIdentityImproved appends one linked correction only when an
// automatic partial estimate lacked exact Anthropic identity metadata and a
// later immutable snapshot now contains that exact model identity.
func (s *Store) RecalculateIfIdentityImproved(ctx context.Context, estimateID, snapshotID seam.OpaqueID) (seam.PricingEstimate, bool, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingEstimate{}, false, err
	}
	var requestJSON, resultJSON, original, idempotenceKey string
	err = tx.QueryRow(ctx, `SELECT request_json,result_json,original_estimate_id,idempotence_key
		FROM pricing_estimates WHERE estimate_id=?`, string(estimateID)).Scan(&requestJSON, &resultJSON, &original, &idempotenceKey)
	_ = tx.Close()
	if err != nil {
		return seam.PricingEstimate{}, false, err
	}
	var request seam.PricingEstimateRequest
	var previous seam.PricingEstimate
	if json.Unmarshal([]byte(requestJSON), &request) != nil || json.Unmarshal([]byte(resultJSON), &previous) != nil {
		return seam.PricingEstimate{}, false, fmt.Errorf("pricing: stored identity correction source invalid")
	}
	if idempotenceKey == "" || previous.Coverage != "partial" || previous.SnapshotID == "" ||
		previous.SnapshotID == snapshotID || request.VendorModelID == "" ||
		request.ModelDisplayName != "" && request.ModelObservationID != "" {
		return seam.PricingEstimate{}, false, nil
	}
	if vendor, ok := seam.PricingSourceVendorID(request.VendorID); ok {
		request.VendorID = vendor
	}
	if request.VendorID != seam.PricingSourceAnthropic {
		return seam.PricingEstimate{}, false, nil
	}
	snapshot, err := s.Snapshot(ctx, snapshotID)
	if err != nil {
		return seam.PricingEstimate{}, false, err
	}
	if snapshot.VendorID != request.VendorID {
		return seam.PricingEstimate{}, false, nil
	}
	name, observation := exactSnapshotIdentity(snapshot, request.VendorModelID)
	if name == "" || observation == "" {
		return seam.PricingEstimate{}, false, nil
	}
	request.ModelDisplayName = name
	request.ModelObservationID = observation
	request.PricingSnapshotID = snapshotID
	calculated := calculate(request, &snapshot)
	if len(calculated.missing) >= len(previous.MissingCategories) {
		return seam.PricingEstimate{}, false, nil
	}
	if prior, found, readErr := s.recalculationFor(ctx, estimateID, snapshotID); readErr != nil || found {
		return prior, found, readErr
	}
	key := refreshRecalculationKey(estimateID, snapshotID)
	corrected, err := s.saveEstimate(ctx, request, &snapshot, estimateID, true, key)
	return corrected, err == nil, err
}

func exactSnapshotIdentity(snapshot seam.PricingSnapshot, vendorModelID string) (string, seam.OpaqueID) {
	name, observation := "", seam.OpaqueID("")
	for _, rate := range snapshot.Rates {
		if rate.VendorID != seam.PricingSourceAnthropic || rate.VendorModelID != vendorModelID ||
			rate.ModelDisplayName == "" || rate.ModelObservationID == "" {
			continue
		}
		if name == "" {
			name, observation = rate.ModelDisplayName, rate.ModelObservationID
			continue
		}
		if name != rate.ModelDisplayName || observation != rate.ModelObservationID {
			return "", ""
		}
	}
	return name, observation
}
