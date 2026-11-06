package pricing

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ListPrice is one model's published input and output price per million
// tokens at the standard service tier in its shortest context band (the band
// a one-token request falls in), from the vendor's latest snapshot. It is the
// same rate selection an estimate uses; Reason names why there is none.
type ListPrice struct {
	VendorID         string
	VendorModelID    string
	InputPerMillion  string
	OutputPerMillion string
	Currency         string
	SnapshotID       seam.OpaqueID
	Reason           string
}

// ListPrice reads the standard-tier, shortest-band price of one model.
func (s *Store) ListPrice(ctx context.Context, vendor, modelID string) ListPrice {
	out := ListPrice{VendorID: vendor, VendorModelID: modelID}
	snapshot, _ := s.latestSnapshot(ctx, vendor)
	if snapshot == nil {
		out.Reason = "no_successful_pricing_snapshot"
		return out
	}
	out.SnapshotID, out.Currency = snapshot.SnapshotID, snapshot.Currency
	one, now := int64(1), time.Now().UTC()
	request := seam.PricingEstimateRequest{VendorID: vendor, VendorModelID: modelID, ServiceTier: "standard",
		Counters: seam.UsageCounters{InputTokens: &one}, AttemptedAt: &now}
	if vendor == seam.PricingSourceAnthropic {
		request.ModelDisplayName, request.ModelObservationID = exactSnapshotIdentity(*snapshot, modelID)
	}
	band := bandFor(request, snapshot)
	input, reason := selectRate(request, snapshot, "input", band)
	if reason != "" {
		out.Reason = "input_" + reason
		return out
	}
	output, reason := selectRate(request, snapshot, "output", band)
	if reason != "" {
		out.Reason = "output_" + reason
		return out
	}
	if input.Currency != "USD" || output.Currency != "USD" {
		out.Reason = "price_not_usd"
		return out
	}
	out.InputPerMillion, out.OutputPerMillion, out.Currency = *input.PricePerMillion, *output.PricePerMillion, "USD"
	return out
}
