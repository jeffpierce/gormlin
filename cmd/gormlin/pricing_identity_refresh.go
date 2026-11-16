package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *pricingHost) refreshForIdentityGap(ctx context.Context, source seam.PricingStatus) {
	need, err := h.Store.IdentityRefreshNeed(ctx, source.VendorID)
	if err != nil {
		h.log.Warn("pricing identity coverage unavailable", "effect", "model_price_coverage_not_checked", "module", "pricing",
			"vendor_id", source.VendorID, "snapshot_id", string(source.SnapshotID),
			"cause", err)
		return
	}
	if !need.Needed {
		return
	}
	key := source.VendorID + "\x00" + need.SourceFingerprint + "\x00" + need.InventoryFingerprint
	h.identityMu.Lock()
	if h.identityAttempts[source.VendorID] == key {
		h.identityMu.Unlock()
		return
	}
	h.identityAttempts[source.VendorID] = key
	h.identityMu.Unlock()

	h.log.Info("pricing identity mapping refresh due", "receipt", true, "module", "pricing",
		"effect", "the pricing page is fetched again and mapped to the models the account lists now",
		"vendor_id", source.VendorID, "snapshot_id", string(need.SnapshotID),
		"recoverable_rate_count", need.RecoverableRateCount,
		"identity_count", need.IdentityCount,
		"source_fingerprint", need.SourceFingerprint,
		"inventory_fingerprint", need.InventoryFingerprint)
	refreshCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	reply, err := h.Refresh(refreshCtx, source.VendorID)
	cancel()
	if ctx.Err() != nil || (err == nil && reply.Status.State == "available") {
		return
	}
	// Refresh reports a page that did not fetch or parse as a refresh_failed
	// state with a nil error. The unmapped snapshot stays in force, and the
	// next scheduled look (refreshDue) is the next attempt for a failed source.
	attrs := []any{"effect", "model_prices_stay_missing_until_a_pricing_refresh_succeeds", "module", "pricing",
		"vendor_id", source.VendorID, "snapshot_id", string(need.SnapshotID),
		"recoverable_rate_count", need.RecoverableRateCount}
	if err != nil {
		attrs = append(attrs, "cause", err)
	} else {
		attrs = append(attrs, "state", reply.Status.State, "failure_code", reply.Status.FailureCode,
			"failure_cause", reply.Status.FailureCause)
	}
	h.log.Warn("pricing identity mapping refresh did not settle", attrs...)
}
