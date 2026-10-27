package pricing

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecalculateIfIdentityImproved appends one linked correction only when an
// automatic partial estimate lacked exact Anthropic identity metadata and a
// later immutable snapshot now contains that exact model identity.
func (s *Store) RecalculateIfIdentityImproved(ctx context.Context, estimateID, snapshotID seam.OpaqueID) (seam.PricingEstimate, bool, error) {
	rec, ok := s.mem.estimate(estimateID)
	if !ok {
		return seam.PricingEstimate{}, false, fmt.Errorf("%w: estimate %s", ErrNotRetained, estimateID)
	}
	request, previous, idempotenceKey := rec.request, rec.result, rec.key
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
	if prior, found := s.recalculationFor(estimateID, snapshotID); found {
		return prior, true, nil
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
