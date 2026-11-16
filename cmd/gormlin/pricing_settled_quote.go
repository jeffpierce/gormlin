package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pricingSettleRetry is how soon a published price source that failed to load
// is fetched again for a request that needs its price. Inside it a request is
// answered from what is loaded, so a computer that is offline does not wait on
// the network for every request.
const pricingSettleRetry = time.Minute

// settledQuote wraps the quote money admission asks before a request is sent.
// A model is reported as having no price only after its published prices were
// brought up to date for that request: a source with no successful snapshot is
// fetched, and a snapshot the account's model list can now name is mapped
// again. Without this a request sent before the prices finished loading would
// be held as if its model had none.
func (h *pricingHost) settledQuote(quote func(context.Context, seam.UsageAttemptView) (seam.PricingEstimate, string)) func(context.Context, seam.UsageAttemptView) (seam.PricingEstimate, string) {
	return func(ctx context.Context, view seam.UsageAttemptView) (seam.PricingEstimate, string) {
		estimate, cause := quote(ctx, view)
		if cause == "" || h == nil {
			return estimate, cause
		}
		vendor, ok := seam.PricingSourceVendorID(view.Attribution.Metadata.VendorID)
		if !ok || vendor == seam.PricingSourceOpenAICompat {
			// An OpenAI-format host's prices come from its own model listing,
			// not from a published page this host can fetch.
			return estimate, cause
		}
		started := time.Now()
		action := h.settle(ctx, vendor)
		if ctx.Err() != nil {
			return estimate, cause
		}
		settled, after := quote(ctx, view)
		h.log.Info("pricing settled before a model was reported without a price", "module", "pricing",
			"operation_id", view.Attribution.OperationID, "attempt_id", view.Attribution.AttemptID,
			"vendor_id", vendor, "vendor_model_id", view.Attribution.SelectedBinding.VendorModelID,
			"action", action, "cause_before", cause, "cause_after", after, "priced_after", after == "",
			"elapsed_ms", time.Since(started).Milliseconds())
		return settled, after
	}
}

// settle brings one published price source up to date and names what it did.
func (h *pricingHost) settle(ctx context.Context, vendor string) string {
	status, err := h.Store.Status(ctx)
	if err != nil {
		return "status_unavailable"
	}
	for _, source := range status.Sources {
		if source.VendorID != vendor {
			continue
		}
		if source.SnapshotID != "" {
			// Prices are loaded; the only thing left to try is naming their
			// rows by the models the account lists now.
			h.refreshForIdentityGap(ctx, source)
			return "identity_mapping_checked"
		}
		h.identityMu.Lock()
		last, tried := h.settleAttempts[vendor]
		due := !tried || time.Since(last) >= pricingSettleRetry
		if due {
			h.settleAttempts[vendor] = time.Now()
		}
		h.identityMu.Unlock()
		if !due {
			return "fetch_tried_within_retry_interval"
		}
		refreshCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		reply, err := h.Refresh(refreshCtx, vendor)
		cancel()
		if err != nil {
			return "fetch_failed"
		}
		return "fetched_state_" + reply.Status.State
	}
	return "source_not_listed"
}
