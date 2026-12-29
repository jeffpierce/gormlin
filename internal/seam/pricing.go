package seam

import (
	"context"
	"time"
)

const (
	SchemaPricingStatus = "gormlin.pricing.status.v1"
	SchemaPricingRead   = "gormlin.pricing.read.v1"
)

const (
	PricingAPIEquivalent = "api_equivalent"
	PricingEstimatedAPI  = "estimated_api_cost"
	PricingCalculationV1 = "exact_decimal_v1"
)

type PricingModelIdentity struct {
	VendorID         string   `json:"vendor_id"`
	VendorModelID    string   `json:"vendor_model_id"`
	DisplayName      string   `json:"display_name"`
	ObservationID    OpaqueID `json:"observation_id"`
	DocumentationURL string   `json:"documentation_url,omitempty"`
}

// PricingModelInventory is supplied by host composition. Price data never
// invents an API identifier from a display name or similar model spelling.
type PricingModelInventory interface {
	ExactPricingIdentities(context.Context, string) ([]PricingModelIdentity, error)
}

type PricingStatus struct {
	ObservationID  OpaqueID   `json:"observation_id,omitempty"`
	VendorID       string     `json:"vendor_id"`
	SourceURL      string     `json:"source_url"`
	State          string     `json:"state"`
	LastObservedAt *time.Time `json:"last_observed_at,omitempty"`
	LastSuccessAt  *time.Time `json:"last_success_at,omitempty"`
	EffectiveDate  string     `json:"effective_date,omitempty"`
	ContentSHA256  string     `json:"content_sha256,omitempty"`
	ParserVersion  string     `json:"parser_version,omitempty"`
	SnapshotID     OpaqueID   `json:"snapshot_id,omitempty"`
	FailureCode    string     `json:"failure_code,omitempty"`
	FailureCause   string     `json:"failure_cause,omitempty"`
}

type PricingRate struct {
	VendorID              string                `json:"vendor_id"`
	VendorModelID         string                `json:"vendor_model_id,omitempty"`
	ModelDisplayName      string                `json:"model_display_name"`
	ModelObservationID    OpaqueID              `json:"model_observation_id,omitempty"`
	ModelDocumentationURL string                `json:"model_documentation_url,omitempty"`
	ServiceTier           string                `json:"service_tier"`
	RatePeriod            string                `json:"rate_period,omitempty"`
	OffPeakWindow         *PricingOffPeakWindow `json:"off_peak_window,omitempty"`
	ContextBand           string                `json:"context_band,omitempty"`
	ContextMinInclusive   *int64                `json:"context_min_inclusive,omitempty"`
	ContextMaxExclusive   *int64                `json:"context_max_exclusive,omitempty"`
	Category              string                `json:"category"`
	Currency              string                `json:"currency"`
	PricePerMillion       *string               `json:"price_per_million_tokens,omitempty"`
	Available             bool                  `json:"available"`
	// WeekdayPeakHours are the hours, Monday to Friday, in which the source
	// charges its peak price, on both the peak and the off_peak row.
	WeekdayPeakHours []PricingPeakHours `json:"weekday_peak_hours,omitempty"`
	// UnpricedReason is set on a row that is not Available because its price
	// cannot be worked out for a request (PriceDependsOnTime and the others).
	UnpricedReason string `json:"unpriced_reason,omitempty"`
	SourceLocator  string `json:"source_locator"`
	// RateSource names the document the price was read from:
	// "published_page" (the vendor's HTML pricing page, the default when
	// empty) or "published_page_markdown" (the vendor's own markdown rendition
	// of that page). RateSourceURL is that exact document when it is not the
	// snapshot's SourceURL.
	RateSource    string `json:"rate_source,omitempty"`
	RateSourceURL string `json:"rate_source_url,omitempty"`
}

// PricingOffPeakWindow is the UTC price window published by a pricing source.
// Weekday peak time is half-open [start,end); weekends may be all off-peak.
type PricingOffPeakWindow struct {
	WeekdayPeakStartMinuteUTC int  `json:"weekday_peak_start_minute_utc"`
	WeekdayPeakEndMinuteUTC   int  `json:"weekday_peak_end_minute_utc"`
	WeekendOffPeakAllDay      bool `json:"weekend_off_peak_all_day"`
}

// PricingPeakHours is one published span of peak hours, [start, end).
type PricingPeakHours struct {
	StartMinuteUTC int `json:"start_minute_utc"`
	EndMinuteUTC   int `json:"end_minute_utc"`
}

// PricingRule is a sentence of the vendor's own that prices rest on besides its
// price table. It is read again with every refresh; without it the costs that
// need it are not known.
type PricingRule struct {
	Name      string `json:"name"`
	Text      string `json:"text"`
	SourceURL string `json:"source_url"`
}

// PricingRuleNoCacheCount: a reply without a count of cached input had none.
const PricingRuleNoCacheCount = "no_cached_count_means_none"

type PricingSnapshot struct {
	SnapshotID         OpaqueID      `json:"snapshot_id"`
	VendorID           string        `json:"vendor_id"`
	SourceURL          string        `json:"source_url"`
	ContentSHA256      string        `json:"content_sha256"`
	ObservedAt         time.Time     `json:"observed_at"`
	EffectiveDate      string        `json:"effective_date,omitempty"`
	ParserVersion      string        `json:"parser_version"`
	CalculationVersion string        `json:"calculation_version"`
	Currency           string        `json:"currency"`
	Rules              []PricingRule `json:"rules,omitempty"`
	Rates              []PricingRate `json:"rates"`
}

type PricingSnapshotList struct {
	VendorID  string            `json:"vendor_id"`
	Snapshots []PricingSnapshot `json:"snapshots"`
}

type PricingStatusReply struct {
	ObservedAt    time.Time             `json:"observed_at"`
	Sources       []PricingStatus       `json:"sources"`
	RefreshPolicy *PricingRefreshPolicy `json:"refresh_policy,omitempty"`
}

type PricingRefreshPolicy struct {
	Enabled              bool  `json:"enabled"`
	CheckIntervalSeconds int64 `json:"check_interval_seconds"`
	MaxAgeSeconds        int64 `json:"max_age_seconds"`
}

type PricingEstimateRequest struct {
	AttemptID               OpaqueID      `json:"attempt_id"`
	OperationID             OpaqueID      `json:"operation_id,omitempty"`
	MeasurementFingerprint  string        `json:"measurement_fingerprint,omitempty"`
	PricingSnapshotID       OpaqueID      `json:"pricing_snapshot_id,omitempty"`
	AccountID               OpaqueID      `json:"account_id"`
	RouteInstanceID         OpaqueID      `json:"route_instance_id"`
	RouteTypeID             OpaqueID      `json:"route_type_id,omitempty"`
	RouteGeneration         int           `json:"route_generation,omitempty"`
	ExecutionMode           ExecutionMode `json:"execution_mode,omitempty"`
	VendorID                string        `json:"vendor_id"`
	VendorModelID           string        `json:"vendor_model_id"`
	UsageModelObservationID OpaqueID      `json:"usage_model_observation_id,omitempty"`
	ModelDisplayName        string        `json:"model_display_name"`
	ModelObservationID      OpaqueID      `json:"model_observation_id,omitempty"`
	ServiceTier             string        `json:"service_tier"`
	ServiceTierBasis        string        `json:"service_tier_basis,omitempty"`
	IntendedClass           string        `json:"intended_class,omitempty"`
	AttemptedAt             *time.Time    `json:"attempted_at,omitempty"`
	EndedAt                 *time.Time    `json:"ended_at,omitempty"`
	Kind                    string        `json:"kind"`
	Counters                UsageCounters `json:"counters"`
	CacheWrite5mTokens      *int64        `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens      *int64        `json:"cache_write_1h_tokens,omitempty"`
	UsageCoverage           string        `json:"usage_coverage"`
	BillingLaneID           string        `json:"billing_lane_id"`
	// GeneratedImages is model-produced image usage priced apart from the
	// chat tokens (internal/pricing/generated_images.go). Absent when none.
	GeneratedImages *PricingGeneratedImages `json:"generated_images,omitempty"`
	// SummedTurn is set when Counters add up several provider requests (a
	// native thread's turn). Long-context bands are decided per request, so
	// pricing reads request sizes from it and never treats Counters as one
	// request. Nil when Counters are one request's own.
	SummedTurn *PricingSummedTurn `json:"summed_turn,omitempty"`
}

// PricingSummedTurn is the single-request evidence behind a turn's summed
// counters.
type PricingSummedTurn struct {
	// LastRequest is the turn's last single request as the provider reported
	// it (a Codex thread's "last" usage); nil when it reported none.
	LastRequest *UsageCounters `json:"last_request,omitempty"`
}

// PricingGeneratedImages is read from the attempt's usage facts.
type PricingGeneratedImages struct {
	// Images counts hosted images by "generator:quality:size" as the provider
	// reported them (OpenAI's image_generation tool).
	Images map[string]int64 `json:"images,omitempty"`
	// PartialImages counts streamed partial images by generator.
	PartialImages map[string]int64 `json:"partial_images,omitempty"`
	// ImageOutputTokens is provider-reported image-modality output (Gemini).
	ImageOutputTokens *int64 `json:"image_output_tokens,omitempty"`
	// ToolTokens are a hosted image tool's reported token counts by
	// "generator:kind" (OpenAI tool_usage.image_gen); kind is text_input,
	// image_input, cached_text_input, cached_image_input or image_output.
	ToolTokens map[string]int64 `json:"tool_tokens,omitempty"`
}

type PricingComponent struct {
	Category        string  `json:"category"`
	ObservedTokens  *int64  `json:"observed_tokens,omitempty"`
	PricePerMillion *string `json:"price_per_million_tokens,omitempty"`
	Amount          *string `json:"amount,omitempty"`
	Currency        string  `json:"currency,omitempty"`
	Coverage        string  `json:"coverage"`
	Reason          string  `json:"reason,omitempty"`
	// ContextBand is the price band the request's input size selects
	// ("short_context", "long_context", "unbanded", "input_unobserved" when the input
	// count was not observed, "unresolved" when the snapshot publishes no
	// threshold). ContextThresholdTokens is the largest input
	// still billed at the short-context rate. RateSource/RateSourceURL name
	// the document the applied price came from.
	ContextBand            string `json:"context_band,omitempty"`
	ContextThresholdTokens *int64 `json:"context_threshold_tokens,omitempty"`
	RateSource             string `json:"rate_source,omitempty"`
	RateSourceURL          string `json:"rate_source_url,omitempty"`
	RatePeriod             string `json:"rate_period,omitempty"`
	RateBasis              string `json:"rate_basis,omitempty"`
	// WeekdayPeakHours are the rate's: in them it is the least that is charged.
	WeekdayPeakHours []PricingPeakHours `json:"weekday_peak_hours,omitempty"`
	// Units/Unit/UnitPrice describe a component priced per item rather than
	// per token (one generated image at its published per-image price).
	Units     *int64  `json:"units,omitempty"`
	Unit      string  `json:"unit,omitempty"`
	UnitPrice *string `json:"unit_price,omitempty"`
}

type PricingEstimate struct {
	EstimateID              OpaqueID           `json:"estimate_id"`
	AttemptID               OpaqueID           `json:"attempt_id"`
	MeasurementFingerprint  string             `json:"measurement_fingerprint,omitempty"`
	AccountID               OpaqueID           `json:"account_id"`
	RouteInstanceID         OpaqueID           `json:"route_instance_id"`
	RouteTypeID             OpaqueID           `json:"route_type_id,omitempty"`
	RouteGeneration         int                `json:"route_generation,omitempty"`
	ExecutionMode           ExecutionMode      `json:"execution_mode,omitempty"`
	BillingLaneID           string             `json:"billing_lane_id"`
	VendorID                string             `json:"vendor_id"`
	VendorModelID           string             `json:"vendor_model_id"`
	UsageModelObservationID OpaqueID           `json:"usage_model_observation_id,omitempty"`
	ModelDisplayName        string             `json:"model_display_name"`
	ModelObservationID      OpaqueID           `json:"model_observation_id,omitempty"`
	ServiceTier             string             `json:"service_tier"`
	ServiceTierBasis        string             `json:"service_tier_basis,omitempty"`
	OriginalEstimateID      OpaqueID           `json:"original_estimate_id,omitempty"`
	Kind                    string             `json:"kind"`
	Amount                  *string            `json:"amount"`
	ValuedSubtotal          *string            `json:"valued_subtotal,omitempty"`
	Currency                *string            `json:"currency"`
	Coverage                string             `json:"coverage"`
	MissingCategories       []string           `json:"missing_categories"`
	SnapshotID              OpaqueID           `json:"pricing_snapshot_id,omitempty"`
	CalculationVersion      string             `json:"calculation_version"`
	CalculatedAt            time.Time          `json:"calculated_at"`
	Components              []PricingComponent `json:"components"`
	// ContextBand/ContextThresholdTokens are the band of the request the
	// estimate was decided from. ContextBandBasis says what selected it: the
	// request's own input tokens ("request_input_tokens"); for a turn summed
	// over several requests, the turn's last request ("last_request_input_tokens")
	// or the whole turn's input as a bound on every request in it
	// ("turn_input_bound"); "request_size_unreported" when a summed turn
	// carried no single-request size. ContextBandRequestInputTokens is the
	// input size it was decided from. Components carry their own band when a
	// turn's requests were priced in different bands. RateSource is the one
	// source of every applied price, or "mixed" (see components) when they differ.
	ContextBand                   string `json:"context_band,omitempty"`
	ContextThresholdTokens        *int64 `json:"context_threshold_tokens,omitempty"`
	ContextBandBasis              string `json:"context_band_basis,omitempty"`
	ContextBandRequestInputTokens *int64 `json:"context_band_request_input_tokens,omitempty"`
	// ContextAboveThreshold is true when that request's input tokens exceed
	// ContextThresholdTokens, that is, it was priced in the higher band.
	ContextAboveThreshold bool   `json:"context_above_threshold,omitempty"`
	RateSource            string `json:"rate_source,omitempty"`
}

// PricingEstimateReader exposes retained immutable estimates for exact usage
// attempt IDs. It is optional so older pricing fakes need not implement it.
type PricingEstimateReader interface {
	EstimatesByAttemptIDs(context.Context, []OpaqueID) ([]PricingEstimate, error)
}

type PricingRefreshReply struct {
	Status   PricingStatus    `json:"status"`
	Snapshot *PricingSnapshot `json:"snapshot,omitempty"`
}

type PricingAuthority interface {
	Refresh(context.Context, string) (PricingRefreshReply, error)
	Status(context.Context) (PricingStatusReply, error)
	Snapshot(context.Context, OpaqueID) (PricingSnapshot, error)
	Snapshots(context.Context, string, int) (PricingSnapshotList, error)
	Estimate(context.Context, PricingEstimateRequest) (PricingEstimate, error)
	EstimateByID(context.Context, OpaqueID) (PricingEstimate, error)
	Recalculate(context.Context, OpaqueID, OpaqueID) (PricingEstimate, error)
}
