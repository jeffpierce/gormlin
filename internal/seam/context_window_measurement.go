package seam

import "time"

// ContextWindowMeasurement is selected-conversation occupancy from a qualified
// request count or an explicitly estimated projection, never daily totals.
//
// MeasurementSource names the OCCUPANCY evidence only: route_inventory is a
// request's provider-reported input count (the name predates window sources),
// native_provider is a native agent turn's count. Where the window came from
// is WindowSource; e.g. measurement_source=route_inventory beside
// window_source=gormlin_default is a provider-counted input measured against
// Gormlin's default window.
const (
	ContextMeasurementRouteInventory = "route_inventory"
	ContextMeasurementNativeProvider = "native_provider"
	// ContextMeasurementConversationEstimate marks Status "estimated": input
	// tokens come from an earlier request that did not match the target.
	ContextMeasurementConversationEstimate = "conversation_estimate"
	// ContextMeasurementLocalEstimate marks Status "estimated" inside message
	// preparation only: no provider count exists, so input tokens are
	// Gormlin's estimate of the prepared request. Never sent on the usage wire.
	ContextMeasurementLocalEstimate = "local_estimate"
)

// Context window sources. Exact runtime evidence precedes an unconfirmed request
// plan, then inventory/documentation/configured/default resolution. Every window and
// every automatic-compaction decision names exactly one; there is always a
// window, so proactive compaction is never disabled for want of a limit.
const (
	ContextWindowSourceRouteInventory   = "route_inventory"
	ContextWindowSourceNativeProvider   = "native_provider"
	ContextWindowSourcePlannedRequest   = "planned_request"
	ContextWindowSourceVendorDocumented = "vendor_documented"
	ContextWindowSourceConfigured       = "configured_window"
	ContextWindowSourceGormlinDefault   = "gormlin_default"
	// ContextWindowCappedLongContextPricing is the WindowCapped reason.
	ContextWindowCappedLongContextPricing = "long_context_pricing_tier"
)

// Context measurement statuses. Observed and estimated carry usage; the rest
// say what was seen instead: the request is in flight, the usage read failed,
// or no measurement was available (Reason names which).
const (
	ContextStatusObserved    = "observed"
	ContextStatusEstimated   = "estimated"
	ContextStatusPending     = "pending"
	ContextStatusFailed      = "failed"
	ContextStatusUnavailable = "unavailable"
)

// HasUsage reports whether the measurement carries an observed or estimated
// input count.
func (m ContextWindowMeasurement) HasUsage() bool {
	return m.Status == ContextStatusObserved || m.Status == ContextStatusEstimated
}

// ContextReasonCrossModelEstimate is the Reason of a conversation_estimate whose
// input count was made by a different model, route or account than the target.
// The guide and tool form a request carries depend on the target's window, so
// such a count is not the target's occupancy; see CountsOtherModel.
const ContextReasonCrossModelEstimate = "cross_model_estimate"

// ContextReasonOtherModelCountReplaced is the Reason of a measurement whose
// other-model count was replaced by the target's own estimate of its next request.
const ContextReasonOtherModelCountReplaced = "other_model_count_replaced"

// CountsOtherModel reports an estimate whose input count came from another
// model. Its consumers (Chat meter, message preparation) replace it with the
// target's own estimate of the next request when one can be made.
func (m ContextWindowMeasurement) CountsOtherModel() bool {
	return m.Status == ContextStatusEstimated && m.MeasurementSource == ContextMeasurementConversationEstimate &&
		m.Reason == ContextReasonCrossModelEstimate
}

type ContextWindowMeasurement struct {
	// WindowEvidence qualifies the denominator independently of input Status.
	WindowEvidence *ContextWindowEvidence `json:"window_evidence,omitempty"`
	// WindowSource names where WindowTokens came from (ContextWindowSource*).
	// WindowSourceReason says why a higher-priority source was not used;
	// WindowSourceVendor names the vendor whose documentation supplied it;
	// WindowSourceDerived marks a documented window computed as the page's
	// context window minus max output because it states no maximum input.
	//
	// WindowModelLimitTokens carries the model's full limit when a memory or
	// operator cap is shown. A model with a long-context price tier also carries
	// the tier (WindowPriceTierTokens).
	// WindowCapped=long_context_pricing_tier: WindowTokens is the tier, so
	// compaction runs before the vendor bills the whole request at its
	// long-context rate. WindowLongContextOptIn: the account opted into the
	// model's full limit, and long-context pricing applies past the tier.
	WindowSource           string `json:"window_source,omitempty"`
	WindowSourceReason     string `json:"window_source_reason,omitempty"`
	WindowSourceVendor     string `json:"window_source_vendor,omitempty"`
	WindowSourceDerived    bool   `json:"window_source_derived,omitempty"`
	WindowCapped           string `json:"window_capped,omitempty"`
	WindowModelLimitTokens *int64 `json:"window_model_limit_tokens,omitempty"`
	WindowPriceTierTokens  *int64 `json:"window_price_tier_tokens,omitempty"`
	WindowLongContextOptIn bool   `json:"window_long_context_opt_in,omitempty"`
	// WindowChoice is the conversation's own choice ("", "price_line",
	// "full"); WindowFullSource names what decided whether the full window is
	// in force ("conversation", "account", or "none"). The control reads the
	// price line from WindowPriceTierTokens (present when the model has one
	// below its limit) and the model limit from WindowModelLimitTokens;
	// WindowCapped is set while the price line is the window.
	WindowChoice           string     `json:"window_choice,omitempty"`
	WindowFullSource       string     `json:"window_full_source,omitempty"`
	BudgetSource           string     `json:"budget_source,omitempty"`
	BudgetReason           string     `json:"budget_reason,omitempty"`
	BudgetConfigRevision   string     `json:"budget_config_revision,omitempty"`
	BudgetOperationID      OpaqueID   `json:"budget_operation_id,omitempty"`
	BudgetStandingAgentID  OpaqueID   `json:"budget_standing_agent_id,omitempty"`
	MeasurementSource      string     `json:"measurement_source,omitempty"`
	Status                 string     `json:"status"`
	Reason                 string     `json:"reason"`
	ConversationID         OpaqueID   `json:"conversation_id,omitempty"`
	InputTokens            *int64     `json:"input_tokens"`
	WindowTokens           *int64     `json:"window_tokens"`
	ConfiguredWindowTokens *int64     `json:"configured_window_tokens,omitempty"`
	UsableTokens           *int64     `json:"usable_tokens"`
	ReserveTokens          *int64     `json:"reserve_tokens"`
	AttemptID              OpaqueID   `json:"attempt_id,omitempty"`
	WindowAttemptID        OpaqueID   `json:"window_attempt_id,omitempty"`
	WindowObservedAt       *time.Time `json:"window_observed_at,omitempty"`
	ObservationID          OpaqueID   `json:"observation_id,omitempty"`
	RequestObservationID   OpaqueID   `json:"request_observation_id,omitempty"`
	ProviderObservationID  OpaqueID   `json:"provider_observation_id,omitempty"`
	ProviderSessionID      string     `json:"provider_session_id,omitempty"`
	ProviderTurnID         string     `json:"provider_turn_id,omitempty"`
	ModelID                string     `json:"model_id,omitempty"`
	SelectedBindingID      OpaqueID   `json:"selected_binding_id,omitempty"`
	ObservedAt             *time.Time `json:"observed_at,omitempty"`
	// Newer request coordinates explain why this durable prior measurement is
	// still shown while a same-selection request has no usable usage yet.
	NewerAttemptID  OpaqueID   `json:"newer_attempt_id,omitempty"`
	NewerAdmittedAt *time.Time `json:"newer_admitted_at,omitempty"`
	// WindowScope is set for a pool or Auto choice (ContextWindowScope).
	WindowScope *ContextWindowScope `json:"window_scope,omitempty"`
}
