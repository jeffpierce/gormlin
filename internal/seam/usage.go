package seam

import (
	"context"
	"encoding/json"
	"time"
)

// All counts are nullable. InputTokens includes prompt cache reads/writes;
// ReasoningTokens is a subset of OutputTokens, never added to it a second time.
type UsageCounters struct {
	InputTokens        *int64 `json:"input_tokens"`
	OutputTokens       *int64 `json:"output_tokens"`
	CacheReadTokens    *int64 `json:"cache_read_tokens"`
	CacheWriteTokens   *int64 `json:"cache_write_tokens"`
	CacheWrite5mTokens *int64 `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens *int64 `json:"cache_write_1h_tokens"`
	ReasoningTokens    *int64 `json:"reasoning_tokens"`
	TotalTokens        *int64 `json:"total_tokens"`
}

// Metadata comes from the exact accepted catalog join, not ID parsing.
type UsageBindingMetadata struct {
	VendorID             string `json:"vendor_id"`
	AccountLabel         string `json:"account_label"`
	BillingLaneID        string `json:"billing_lane_id"`
	IntendedClass        string `json:"intended_class"`
	ConfiguredAuthSource string `json:"configured_auth_source"`
}

// UsageModelWindow records the actual inventory receipt read at admission,
// independently of the accepted picker's observation. It lives in the existing
// usage JSON projection, so a refresh cannot rewrite this historical evidence.
type UsageModelWindow struct {
	ObservationID   OpaqueID   `json:"observation_id"`
	VendorModelID   string     `json:"vendor_model_id"`
	InputTokenLimit int64      `json:"input_token_limit"`
	ObservedAt      *time.Time `json:"observed_at,omitempty"`
}

type UsageAttribution struct {
	Purpose string `json:"purpose,omitempty"`
	// RequestedBy names the MCP server a sampling request was made for.
	RequestedBy           string                     `json:"requested_by,omitempty"`
	ReplyMaxTokens        int64                      `json:"reply_max_tokens,omitempty"`
	ContextWindowTokens   *int64                     `json:"context_window_tokens,omitempty"`
	FullInputWindow       bool                       `json:"full_input_window,omitempty"`
	ContextCompaction     *ContextCompactionSettings `json:"context_compaction,omitempty"`
	AttemptID             OpaqueID                   `json:"attempt_id"`
	OperationID           OpaqueID                   `json:"operation_id"`
	TraceID               OpaqueID                   `json:"trace_id"`
	CommandID             OpaqueID                   `json:"command_id"`
	MessageID             OpaqueID                   `json:"message_id"`
	MessageGeneration     int                        `json:"message_generation"`
	ConversationID        OpaqueID                   `json:"conversation_id"`
	HeadID                OpaqueID                   `json:"head_id"`
	Generation            int                        `json:"generation"`
	StandingAgentID       OpaqueID                   `json:"standing_agent_id"`
	AgentRunID            *OpaqueID                  `json:"agent_run_id"`
	DispatchOrdinal       int                        `json:"dispatch_ordinal"`
	RequestedBinding      BindingCoordinate          `json:"requested_binding"`
	SelectedBinding       BindingCoordinate          `json:"selected_binding"`
	SelectedRouteModel    *RouteModelCoordinate      `json:"selected_route_model,omitempty"`
	ModelWindow           *UsageModelWindow          `json:"model_window,omitempty"`
	Metadata              UsageBindingMetadata       `json:"metadata"`
	CredentialReferenceID CredentialReferenceID      `json:"credential_reference_id"`
	CredentialGeneration  int64                      `json:"credential_generation"`
	CredentialSource      string                     `json:"credential_source"`
	EffectiveAuthSource   *string                    `json:"effective_auth_source"`
	AuthEvidenceClass     string                     `json:"auth_evidence_class"`
	ConfigRevision        ConfigRevision             `json:"config_revision"`
	NativeContextMode     string                     `json:"native_context_mode"`
	SourceReceiptID       OpaqueID                   `json:"source_receipt_id"`
	ProviderSession       *ProviderSession           `json:"provider_session"`
	AdmittedAt            time.Time                  `json:"admitted_at"`
}

// Observation scopes: request_cumulative is one HTTP request's latest totals;
// thread_cumulative is native thread lifetime usage. Last never independently
// adds to cumulative totals. RawFacts contains numeric usage facts only.
type UsageObservation struct {
	Source              string                 `json:"source"`
	SourceKey           string                 `json:"source_key"`
	Scope               string                 `json:"scope"`
	Counters            UsageCounters          `json:"counters"`
	Last                *UsageCounters         `json:"last"`
	RawFacts            json.RawMessage        `json:"raw_facts"`
	ContextWindow       *ContextWindowEvidence `json:"context_window,omitempty"`
	ProviderRequestID   string                 `json:"provider_request_id"`
	ProviderSession     *ProviderSession       `json:"provider_session"`
	ObservedServiceTier string                 `json:"observed_service_tier,omitempty"`
	// Allowance is the subscription allowance the provider reported with this
	// response; nil when it reported none (API-key traffic, other providers).
	Allowance     *Allowance `json:"allowance,omitempty"`
	ObservedAt    time.Time  `json:"observed_at"`
	EvidenceClass string     `json:"evidence_class"`
	Complete      bool       `json:"complete"`
	Reason        string     `json:"reason"`
}

// ObservedDestination is where the serving endpoint itself reported the
// selected model runs, read before the request was sent. Empty means nothing
// was observed, or the route has only one destination (a direct cloud API).
type ObservedDestination string

const (
	// DestinationLocal: the endpoint holds the model's weights and runs it.
	DestinationLocal ObservedDestination = "local"
	// DestinationRemote: the endpoint forwards the model to its remote host.
	DestinationRemote ObservedDestination = "remote"
)

type UsageEffect struct {
	// GuideTokens estimates the built-in guide in the encoded body. Zero
	// records a known omission; nil means the encoder provided no evidence.
	GuideTokens         *int64                `json:"guide_tokens,omitempty"`
	ProviderSession     *ProviderSession      `json:"provider_session"`
	NativeContinuation  *ContinuationDecision `json:"native_continuation,omitempty"`
	ObservedDestination ObservedDestination   `json:"observed_destination,omitempty"`
	ObservedAt          time.Time             `json:"observed_at"`
}

type UsageAttemptResult struct {
	TerminalEvent StreamEventType `json:"terminal_event"`
	// StopReason is why the provider ended the turn, when it said; empty for
	// a request that ended without one (refused, failed or cancelled early).
	StopReason StopReason `json:"stop_reason,omitempty"`
	Outcome    string     `json:"outcome"`
	Reason     string     `json:"reason"`
	FinishedAt time.Time  `json:"finished_at"`
	// NoEffectQualified is true only when the adapter synchronously returned
	// before UsageObserver.BeforeEffect was ever called. It is not inferred
	// from a failed, cancelled, or timed-out outcome.
	NoEffectQualified bool `json:"no_effect_qualified"`
	// HostEstimate is the host's own measurement of the request, used only
	// when the request reached the provider and the provider reported no usage.
	HostEstimate *UsageHostEstimate `json:"host_estimate,omitempty"`
}

// BeforeEffect commits the possible request before HTTP Do or native turn/start;
// failure must prevent that effect. Observe is host-owned durable capture.
type UsageObserver interface {
	BeforeEffect(context.Context, UsageEffect) error
	Observe(context.Context, UsageObservation) error
}

// UsageDispatchObserver records the durable point immediately before an
// admitted provider request or native turn is issued. It is distinct from
// BeforeEffect: a reserved effect may remain uncertain when dispatch never
// reaches the provider boundary.
type UsageDispatchObserver interface {
	DispatchStarted(context.Context, time.Time) error
}

// LateUsageObserver retains qualified native usage that arrived after terminal
// publication without changing the terminal attempt accounting.
type LateUsageObserver interface {
	ObserveLate(context.Context, UsageObservation) error
}

// NativeUsageTurnObserver binds the exact native turn once turn/start
// returns, before late usage can be accepted.
type NativeUsageTurnObserver interface {
	ObserveNativeTurn(context.Context, ProviderSession) error
}

type UsageWriter interface {
	BeginAttempt(context.Context, UsageAttribution) error
	MarkEffect(context.Context, OpaqueID, UsageEffect) error
	Observe(context.Context, OpaqueID, UsageObservation) error
	FinishAttempt(context.Context, OpaqueID, UsageAttemptResult) error
}

// UsageDispatchWriter persists the provider-boundary marker used for Calls.
type UsageDispatchWriter interface {
	MarkDispatched(context.Context, OpaqueID, time.Time) error
}

// LateUsageWriter is optional so isolated legacy stores need not implement the
// post-terminal evidence path.
type LateUsageWriter interface {
	ObserveLate(context.Context, OpaqueID, UsageObservation) error
}

// NativeUsageTurnWriter is optional so non-native usage stores keep their
// existing writer contract.
type NativeUsageTurnWriter interface {
	BindNativeTurn(context.Context, OpaqueID, ProviderSession) error
}

// ObserveProviderHandoff notifies the optional inbox observer once the
// provider accepted the request (a 2xx response, or a turn the app-server
// acknowledged); a rejected request never calls it. It cannot change the
// request's outcome. Adapters call this inline before consuming the reply.
func ObserveProviderHandoff(ctx context.Context, observer UsageObserver) {
	if o, ok := observer.(interface{ ObserveProviderHandoff(context.Context) }); ok {
		o.ObserveProviderHandoff(ctx)
	}
}
