package seam

import (
	"encoding/json"
	"time"
)

// The durable receipt and the typed error event, split from messages.go only
// to keep both files under the 300-line house limit.

// Receipt is gormlin.message.receipt.v1 (wire-contract.v1.md:109-136).
//
// The receipt is durable evidence, not a billing assertion. It records
// intended and observed billing separately; a missing provider billing signal
// is recorded as unavailable (wire-contract.v1.md:136).
type Receipt struct {
	NativeCatalogRefresh *NativeCatalogRefreshRef `json:"native_catalog_refresh,omitempty"`
	AgentDefinition      *AcceptedAgentDefinition `json:"accepted_agent_definition,omitempty"`
	NativeHome           NativeHomeAffinity       `json:"native_home,omitzero"`
	Envelope

	// ReceiptID is immutable receipt identity.
	ReceiptID OpaqueID `json:"receipt_id"`
	CommandID OpaqueID `json:"command_id"`
	Outcome   Outcome  `json:"outcome"`
	// IntendedBinding is the exact binding requested by the command.
	IntendedBinding    BindingCoordinate     `json:"intended_binding"`
	IntendedRouteModel *RouteModelCoordinate `json:"intended_route_model,omitempty"`
	// ActualBinding is the exact binding reached, null when no dispatch
	// occurred.
	ActualBinding    *BindingCoordinate    `json:"actual_binding"`
	ActualRouteModel *RouteModelCoordinate `json:"actual_route_model,omitempty"`
	RequestSettings  *ModelRequestSettings `json:"request_settings,omitempty"`
	// RequestAdjustments is what the final provider request did not carry as
	// accepted (closed reasons only); empty when it carried every setting.
	RequestAdjustments []RequestAdjustment `json:"request_adjustments,omitempty"`
	// RouteGeneration is the generation of the actual route instance.
	RouteGeneration *int `json:"route_generation"`
	// CredentialReferenceID is a reference only, never credential material.
	CredentialReferenceID *CredentialReferenceID `json:"credential_reference_id"`
	// CredentialGeneration is the resolver generation observed, or null if the
	// credential was never resolved.
	CredentialGeneration *int64                   `json:"credential_generation"`
	ProviderSession      *ProviderSession         `json:"provider_session"`
	Usage                *Usage                   `json:"usage"`
	UsageAttemptIDs      []OpaqueID               `json:"usage_attempt_ids,omitempty"`
	Billing              Billing                  `json:"billing"`
	Fallback             Fallback                 `json:"fallback"`
	Resumption           Resumption               `json:"resumption"`
	Continuation         *ContinuationDecision    `json:"continuation,omitempty"`
	Recovery             *RecoveryReceiptEvidence `json:"recovery,omitempty"`
	Timing               Timing                   `json:"timing"`
	Evidence             []Evidence               `json:"evidence"`
	Error                *TypedError              `json:"error"`
}

// ProviderSession is provider session/thread identity and provider generation.
// It is never used as conversation identity (wire-contract.v1.md:126,
// identity-coordinates.v1.md:43).
type ProviderSession struct {
	// ProviderSessionID is the Anthropic request/session or Codex thread
	// coordinate.
	ProviderSessionID string `json:"provider_session_id"`
	// ProviderTurnID is the Codex turn coordinate, which turn/steer requires
	// alongside the thread ID (wire-contract.v1.md:203). Empty for routes with
	// no turn coordinate.
	//
	// F01 PROPOSAL for the field name; the identity contract names only
	// provider_session_id.
	ProviderTurnID string `json:"provider_turn_id,omitempty"`
	// ProviderGeneration is the provider's own generation when it exposes one.
	ProviderGeneration   *int64                          `json:"provider_generation"`
	StandingInstructions *NativeStandingInstructionState `json:"standing_instructions,omitempty"`
}

// Usage is redacted provider usage facts with source and confidence
// (wire-contract.v1.md:127).
type Usage struct {
	Source     string `json:"source"`
	Confidence string `json:"confidence"`
	// ObservedServiceTier is the exact tier returned by the provider. It is
	// separate from request configuration and may be empty when unavailable.
	ObservedServiceTier string `json:"observed_service_tier,omitempty"`
	// Facts carries the redacted usage numbers the provider reported.
	//
	// F01 PROPOSAL for the field name: the wire contract names source and
	// confidence but does not enumerate the usage facts themselves, and F01
	// does not invent a token-accounting schema for two providers that report
	// differently.
	Facts json.RawMessage `json:"facts"`
}

// Billing separates intent from observation. IntendedLane is not proof of
// observed billing, and "unavailable" is the ObservedClassification when no provider billing signal is observed
// (wire-contract.v1.md:128, 136).
type Billing struct {
	BillingLaneID          string     `json:"billing_lane_id,omitempty"`
	IntendedClass          string     `json:"intended_class,omitempty"`
	IntendedLane           string     `json:"intended_lane"`
	ObservedClassification string     `json:"observed_classification"`
	EvidenceKind           string     `json:"evidence_kind"`
	ObservedAt             *time.Time `json:"observed_at"`
}

// Fallback records an explicit policy edge. F01 registers no fallback edge, so
// every F01 receipt carries the empty value (wire-contract.v1.md:129, 217).
type Fallback struct {
	PolicyID  string `json:"policy_id"`
	Attempted bool   `json:"attempted"`
	Decision  string `json:"decision"`
}

// Resumption records the resumption decision (wire-contract.v1.md:130). A
// provider session may be reused only when the receipt names that session and
// classification selected resume_existing (operation-envelope.v1.md:56).
type Resumption struct {
	Status           string `json:"status"`
	SourceGeneration *int   `json:"source_generation"`
	Decision         string `json:"decision"`
}

// Timing carries the three authority timestamps and no secret content
// (wire-contract.v1.md:131).
type Timing struct {
	AcceptedAt        time.Time  `json:"accepted_at"`
	DispatchStartedAt *time.Time `json:"dispatch_started_at"`
	TerminalAt        *time.Time `json:"terminal_at"`
}

// Evidence is one bounded evidence row: source, provider request ID, HTTP
// status or app-server event class, and redaction status
// (wire-contract.v1.md:132).
type Evidence struct {
	Source            string `json:"source"`
	ProviderRequestID string `json:"provider_request_id,omitempty"`
	// ProviderStatus carries the HTTP status for an HTTP route or the
	// app-server event class for the stdio route; the Codex app-server has no
	// HTTP status (wire-contract.v1.md:276-277), so this is a string rather
	// than a number in order to carry both without loss.
	ProviderStatus string `json:"provider_status,omitempty"`
	// ProviderErrorCode is an adapter allowlisted response code, never a raw
	// provider message or response body. It qualifies status-only retry policy.
	ProviderErrorCode string `json:"provider_error_code,omitempty"`
	// RetryAfterMS is the bounded Retry-After response header when observed.
	// It is evidence only; a retry requires a separate policy decision.
	RetryAfterMS    *int64 `json:"retry_after_ms,omitempty"`
	RedactionStatus string `json:"redaction_status"`
}

// ErrorEvent is gormlin.message.error.v1 (operation-envelope.v1.md:63-73).
//
// CONTRACT CONTRADICTION, resolved in favor of the wire contract per the F01
// brief: operation-envelope.v1.md:70-71 lists underlying_cause as a sibling of
// error, while wire-contract.v1.md:140-149 makes it a required field of the
// error itself. This event therefore carries the cause nested inside Error and
// has no sibling underlying_cause field. An amendment to align
// operation-envelope.v1.md is a join item, not an edit this package makes.
type ErrorEvent struct {
	Envelope

	MessageID         OpaqueID      `json:"message_id"`
	MessageGeneration int           `json:"message_generation"`
	Error             TypedError    `json:"error"`
	EvidenceRefs      []EvidenceRef `json:"evidence_refs"`
}

// EvidenceRef is a typed reference to redacted logs, headers, or event classes
// (operation-envelope.v1.md:72).
//
// F01 PROPOSAL for the field names: the contract requires typed references but
// does not freeze their shape.
type EvidenceRef struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}
