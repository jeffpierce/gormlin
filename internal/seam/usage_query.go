package seam

import (
	"context"
	"time"
)

const SchemaUsageSummary = "gormlin.usage.summary.v1"

type UsageFilter struct {
	AccountID       OpaqueID `json:"account_id,omitempty"`
	RouteInstanceID OpaqueID `json:"route_instance_id,omitempty"`
	ModelBindingID  OpaqueID `json:"model_binding_id,omitempty"`
	BillingLaneID   string   `json:"billing_lane_id,omitempty"`
	ConversationID  OpaqueID `json:"conversation_id,omitempty"`
}

// Nil window bounds select the current UTC calendar day, explicitly labeled.
// Cursor pins the resolved window/filter and offset; ExpectedRevision is
// required for another page. Calendar pagination sends the resolved date.
type UsageSummaryRequest struct {
	CalendarDate          string            `json:"calendar_date,omitempty"`
	CalendarTimezone      string            `json:"calendar_timezone,omitempty"`
	SelectedBindingID     OpaqueID          `json:"selected_binding_id,omitempty"`
	ContextConversationID OpaqueID          `json:"context_conversation_id,omitempty"`
	SelectedRouteModel    *RouteModelIntent `json:"selected_route_model,omitempty"`
	WindowStart           *time.Time        `json:"window_start,omitempty"`
	WindowEnd             *time.Time        `json:"window_end,omitempty"`
	Filter                UsageFilter       `json:"filter"`
	Limit                 int               `json:"limit,omitempty"`
	Cursor                string            `json:"cursor,omitempty"`
	ExpectedRevision      string            `json:"expected_revision,omitempty"`
}

type UsageTotals struct {
	Counters           UsageCounters      `json:"counters"`
	TokenCoverage      UsageTokenCoverage `json:"token_coverage"`
	Attempts           int                `json:"attempts"`
	Calls              *int               `json:"calls"`
	UnmarkedCalls      int                `json:"unmarked_calls"`
	EffectAttempts     int                `json:"effect_attempts"`
	CompleteAttempts   int                `json:"complete_attempts"`
	PartialAttempts    int                `json:"partial_attempts"`
	UnobservedAttempts int                `json:"unobserved_attempts"`
}

// Token coverage describes the displayed input/output totals independently
// of request outcome, billing, pricing and optional ancillary counters.
type UsageTokenCoverage struct {
	InputGapAttempts  int `json:"input_gap_attempts"`
	OutputGapAttempts int `json:"output_gap_attempts"`
	PendingAttempts   int `json:"pending_attempts"`
}

type UsageBucket struct {
	VendorID                      string      `json:"vendor_id"`
	AccountID                     OpaqueID    `json:"account_id"`
	AccountLabel                  string      `json:"account_label"`
	RouteInstanceID               OpaqueID    `json:"route_instance_id"`
	RouteGeneration               int         `json:"route_generation"`
	RouteTypeID                   OpaqueID    `json:"route_type_id"`
	ModelBindingID                OpaqueID    `json:"model_binding_id"`
	VendorModelID                 string      `json:"vendor_model_id"`
	BillingLaneID                 string      `json:"billing_lane_id"`
	IntendedClass                 string      `json:"intended_class"`
	ObservedBillingClassification *string     `json:"observed_billing_classification"`
	BillingEvidenceClass          string      `json:"billing_evidence_class"`
	MoneyAmount                   *string     `json:"money_amount"`
	MoneyCurrency                 *string     `json:"money_currency"`
	Totals                        UsageTotals `json:"totals"`
}

type UsageAttemptView struct {
	Attribution         UsageAttribution              `json:"attribution"`
	EffectAt            *time.Time                    `json:"effect_at"`
	DispatchedAt        *time.Time                    `json:"dispatched_at"`
	FinishedAt          *time.Time                    `json:"finished_at"`
	NoEffectQualified   bool                          `json:"no_effect_qualified"`
	Outcome             string                        `json:"outcome"`
	Coverage            string                        `json:"coverage"`
	Reason              string                        `json:"reason"`
	StopReason          StopReason                    `json:"stop_reason,omitempty"`
	ObservedDestination ObservedDestination           `json:"observed_destination,omitempty"`
	Counters            UsageCounters                 `json:"counters"`
	EvidenceCount       int                           `json:"evidence_count"`
	FirstEvidenceID     OpaqueID                      `json:"first_evidence_id"`
	LatestEvidenceID    OpaqueID                      `json:"latest_evidence_id"`
	LastSource          string                        `json:"last_source"`
	LastObservedAt      *time.Time                    `json:"last_observed_at"`
	LastObservationID   OpaqueID                      `json:"last_observation_id,omitempty"`
	UsageEvidenceClass  string                        `json:"usage_evidence_class"`
	ReceiptID           OpaqueID                      `json:"receipt_id"`
	ProviderRequestID   string                        `json:"provider_request_id"`
	ProviderSession     *ProviderSession              `json:"provider_session"`
	NativeContinuation  *ContinuationDecision         `json:"native_continuation,omitempty"`
	LastObservation     *UsageObservation             `json:"last_observation"`
	PolicyDecision      *RequestPolicyDecision        `json:"policy_decision,omitempty"`
	TimePolicyDecision  *TimePolicyDecision           `json:"time_policy_decision,omitempty"`
	MoneyPolicyDecision *MoneyPolicyDecision          `json:"money_policy_decision,omitempty"`
	PolicyAuthorization *PolicyAdmissionAuthorization `json:"policy_authorization,omitempty"`
	// RecordedCost is the cost the usage line carried when the request
	// finished. Only a view rebuilt from a usage line has one; valuation
	// returns it instead of re-pricing the request at today's rates.
	RecordedCost *UsageRecordedCost `json:"recorded_cost,omitempty"`
	// HostEstimate is set when Counters are the host's estimate, not the
	// provider's count (Coverage is then "estimated").
	HostEstimate *UsageHostEstimate `json:"host_estimate,omitempty"`
}

// UsageRecordedCost is the estimated money a finished request was valued at.
type UsageRecordedCost struct {
	Amount   string    `json:"amount"`
	Currency string    `json:"currency"`
	Coverage string    `json:"coverage"`
	At       time.Time `json:"at"`
	// ContextBand and ContextThresholdTokens are the input-size band the
	// request was priced in; empty for models with no band.
	ContextBand            string `json:"context_band,omitempty"`
	ContextThresholdTokens *int64 `json:"context_threshold_tokens,omitempty"`
}

type UsageSummaryReply struct {
	CalendarDate          string                   `json:"calendar_date"`
	CalendarTimezone      string                   `json:"calendar_timezone"`
	Providers             []UsageGroup             `json:"providers"`
	Agents                []UsageGroup             `json:"agents"`
	Sessions              []UsageGroup             `json:"sessions"`
	Lanes                 []UsageGroup             `json:"lanes"`
	Live                  UsageLiveProjection      `json:"live"`
	ContextWindow         ContextWindowMeasurement `json:"context_window"`
	Revision              string                   `json:"revision"`
	AsOf                  time.Time                `json:"as_of"`
	WindowStart           time.Time                `json:"window_start"`
	WindowEnd             time.Time                `json:"window_end"`
	Timezone              string                   `json:"timezone"`
	Filter                UsageFilter              `json:"filter"`
	Totals                UsageTotals              `json:"totals"`
	Buckets               []UsageBucket            `json:"buckets"`
	Attempts              []UsageAttemptView       `json:"attempts"`
	Valuation             *UsageValuationReply     `json:"valuation,omitempty"`
	ValuationReason       string                   `json:"valuation_reason,omitempty"`
	WindowValuation       *UsageWindowValuation    `json:"window_valuation,omitempty"`
	WindowValuationReason string                   `json:"window_valuation_reason,omitempty"`
	PlanCredits           []UsagePlanCredit        `json:"plan_credits"`
	Allowances            []AccountAllowance       `json:"allowances"`
	PlanCreditReason      string                   `json:"plan_credit_reason,omitempty"`
	Billing               *BillingSummary          `json:"billing,omitempty"`
	NextCursor            string                   `json:"next_cursor"`
	Error                 *TypedError              `json:"error,omitempty"`
}

// ContextWindowMeasurement is the last observed provider request in the
// selected conversation, never an estimate from daily accounting totals.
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

// Context window sources, in resolution order. Every measured window and
// every automatic-compaction decision names exactly one; there is always a
// window, so proactive compaction is never disabled for want of a limit.
const (
	ContextWindowSourceRouteInventory   = "route_inventory"
	ContextWindowSourceNativeProvider   = "native_provider"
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

type ContextWindowMeasurement struct {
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

type UsageContextReader interface {
	LatestConversationAttempt(context.Context, OpaqueID) (*UsageAttemptView, error)
}

// UsageRecentContextReader is an optional bounded read of the newest admitted
// conversation attempts (newest first, compaction requests excluded). It lets
// the context measurement estimate occupancy across a model switch.
type UsageRecentContextReader interface {
	RecentConversationAttempts(ctx context.Context, conversationID OpaqueID, limit int) ([]UsageAttemptView, error)
}

// UsagePriorContextReader is an optional durable read of the latest completed
// same-selection attempt before an admission. It does not change accounting's
// LatestConversationAttempt behavior or any other reader's contract.
type UsagePriorContextReader interface {
	PreviousCompletedContextAttempt(context.Context, UsageAttribution) (*UsageAttemptView, error)
}

// UsageModelWindowReader reads earlier window evidence from this exact accepted
// operation. It never substitutes another conversation or logical selection.
type UsageModelWindowReader interface {
	RetainedOperationModelWindow(context.Context, UsageAttribution) (*UsageAttemptView, error)
}

type UsageReader interface {
	Summary(context.Context, UsageSummaryRequest) (UsageSummaryReply, error)
}

// UsageWindowAttemptReader returns the exact normalized attempts for a pinned
// summary window, independent of detail-page pagination.
type UsageWindowAttemptReader interface {
	AttemptsInWindow(context.Context, UsageFilter, time.Time, time.Time, string) ([]UsageAttemptView, error)
}
