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
	_, err = h.Refresh(refreshCtx, source.VendorID)
	cancel()
	if err != nil && ctx.Err() == nil {
		h.log.Warn("pricing identity mapping refresh did not settle", "effect", "model_prices_may_be_missing", "module", "pricing",
			"vendor_id", source.VendorID, "snapshot_id", string(need.SnapshotID), "cause", err)
	}
}
