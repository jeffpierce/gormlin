package seam

import (
	"context"
	"time"
)

const SchemaUsageValuation = "gormlin.usage.valuation.v1"

const (
	UsageValuationEstimated     = "estimated"
	UsageValuationNotApplicable = "not_applicable"
	UsageValuationUnavailable   = "unavailable"
)

type UsageAttemptReader interface {
	AttemptsByID(context.Context, []OpaqueID) ([]UsageAttemptView, error)
}

type UsageAttemptValuation struct {
	AttemptID              OpaqueID         `json:"attempt_id"`
	MeasurementFingerprint string           `json:"measurement_fingerprint,omitempty"`
	State                  string           `json:"state"`
	Kind                   string           `json:"kind,omitempty"`
	Reason                 string           `json:"reason,omitempty"`
	Estimate               *PricingEstimate `json:"estimate,omitempty"`
}

// UnpricedRequestRunning stands for the reasons of a request that has not
// ended: its counts and its cost come when it does.
const UnpricedRequestRunning = "request_running"

// UnpricedReasons is what a request's known cost leaves out, as codes; empty
// when the whole cost is known or the request has none (local, no effect).
// A line saved before its reasons were kept answers estimate_coverage_<coverage>.
func UnpricedReasons(v UsageAttemptValuation) []string {
	switch {
	case v.State == UsageValuationNotApplicable:
		return nil
	case v.State != UsageValuationEstimated || v.Estimate == nil:
		if v.Reason == "" {
			return []string{"attempt_estimate_missing"}
		}
		return []string{v.Reason}
	case v.Estimate.Coverage == "complete" && v.Estimate.Amount != nil:
		return nil
	case len(v.Estimate.MissingCategories) == 0:
		return []string{"estimate_coverage_" + v.Estimate.Coverage}
	}
	return v.Estimate.MissingCategories
}

type UsageValuationReply struct {
	ObservedAt time.Time               `json:"observed_at"`
	Attempts   []UsageAttemptValuation `json:"attempts"`
}

// UsageWindowValuation is a published-price estimate over every eligible
// attempt in one pinned summary window, grouped by exact provider model and
// service tier. It is informational and never represents an invoice amount.
type UsageWindowValuation struct {
	ObservedAt       time.Time             `json:"observed_at"`
	EstimatedAPICost *UsageValuationTotal  `json:"estimated_api_cost,omitempty"`
	APIEquivalent    *UsageValuationTotal  `json:"api_equivalent,omitempty"`
	Models           []UsageModelValuation `json:"models"`
	// Groups values the same eligible attempts by the summary's own group
	// identities (provider vendor ID, standing agent ID, conversation ID,
	// intended lane), one row per group and kind. Host-owned arithmetic; the
	// frontend displays these rows and never sums decimal strings itself.
	Groups []UsageGroupValuation `json:"groups"`
}

// Usage group valuation dimensions; IDs match seam.UsageGroup.ID exactly.
const (
	UsageGroupProvider = "provider"
	UsageGroupAgent    = "agent"
	UsageGroupSession  = "session"
	UsageGroupLane     = "lane"
)

// UsageGroupValuation is the published-price estimate for one summary group
// and kind. A group whose priced attempts disagree on currency has no amount
// and carries the mixed_currency reason.
type UsageGroupValuation struct {
	Dimension        string   `json:"dimension"`
	ID               string   `json:"id"`
	VendorIDs        []string `json:"vendor_ids"`
	RateVendorIDs    []string `json:"rate_vendor_ids"`
	Kind             string   `json:"kind"`
	Currency         string   `json:"currency,omitempty"`
	AttemptCount     int      `json:"attempt_count"`
	ValuedAttempts   int      `json:"valued_attempts"`
	UnpricedAttempts int      `json:"unpriced_attempts"`
	// PartialAttempts are valued attempts whose estimate omits categories.
	// They are also counted in UnpricedAttempts; attempts with no usable
	// estimate at all are UnpricedAttempts - PartialAttempts.
	PartialAttempts int `json:"partial_attempts"`
	// EstimatedAttempts are valued attempts whose token counters are the host's
	// estimate because the provider reported no usage. They are priced, not
	// unpriced, and not counted in PartialAttempts.
	EstimatedAttempts int      `json:"estimated_attempts"`
	UnpricedReasons   []string `json:"unpriced_reasons,omitempty"`
	ValuedSubtotal    string   `json:"valued_subtotal"`
	Amount            *string  `json:"amount,omitempty"`
	Coverage          string   `json:"coverage"`
}

type UsageValuationTotal struct {
	Currency         string `json:"currency,omitempty"`
	AttemptCount     int    `json:"attempt_count"`
	ValuedAttempts   int    `json:"valued_attempts"`
	UnpricedAttempts int    `json:"unpriced_attempts"`
	// PartialAttempts are valued attempts whose estimate omits categories.
	// They are also counted in UnpricedAttempts; attempts with no usable
	// estimate at all are UnpricedAttempts - PartialAttempts.
	PartialAttempts int `json:"partial_attempts"`
	// EstimatedAttempts are valued attempts whose token counters are the host's
	// estimate because the provider reported no usage. They are priced, not
	// unpriced, and not counted in PartialAttempts.
	EstimatedAttempts int     `json:"estimated_attempts"`
	ValuedSubtotal    string  `json:"valued_subtotal"`
	Amount            *string `json:"amount,omitempty"`
	Coverage          string  `json:"coverage"`
}

type UsageModelValuation struct {
	VendorID         string   `json:"vendor_id"`
	AccountID        OpaqueID `json:"account_id"`
	RouteInstanceID  OpaqueID `json:"route_instance_id"`
	VendorModelID    string   `json:"vendor_model_id"`
	ModelDisplayName string   `json:"model_display_name,omitempty"`
	IntendedClass    string   `json:"intended_class"`
	Kind             string   `json:"kind"`
	ServiceTier      string   `json:"service_tier,omitempty"`
	Currency         string   `json:"currency,omitempty"`
	AttemptCount     int      `json:"attempt_count"`
	ValuedAttempts   int      `json:"valued_attempts"`
	UnpricedAttempts int      `json:"unpriced_attempts"`
	// PartialAttempts are valued attempts whose estimate omits categories.
	// They are also counted in UnpricedAttempts; attempts with no usable
	// estimate at all are UnpricedAttempts - PartialAttempts.
	PartialAttempts int `json:"partial_attempts"`
	// EstimatedAttempts are valued attempts whose token counters are the host's
	// estimate because the provider reported no usage. They are priced, not
	// unpriced, and not counted in PartialAttempts.
	EstimatedAttempts int      `json:"estimated_attempts"`
	UnpricedReasons   []string `json:"unpriced_reasons,omitempty"`
	ValuedSubtotal    string   `json:"valued_subtotal"`
	Amount            *string  `json:"amount,omitempty"`
	Coverage          string   `json:"coverage"`
}

// UsageValuator is a read-side join over canonical usage and immutable prices.
// It has no provider effects and is not part of chat dispatch.
type UsageValuator interface {
	ValueAttempts(context.Context, []OpaqueID) (UsageValuationReply, error)
}

// UsageCapturedValuator prices an already captured normalized view set without
// rereading it, preserving the summary revision and attribution snapshot.
type UsageCapturedValuator interface {
	ValueCapturedAttempts(context.Context, []UsageAttemptView) (UsageValuationReply, error)
}
