package seam

// The typed error contract of wire-contract.v1.md:138-172.
//
// MessageOutcomeClassifier (OWN-OUTCOME-CLASSIFIER-001, implemented by
// internal/outcome) owns the defaults in this file. A provider adapter may
// attach evidence that changes a classification only through that owner
// (wire-contract.v1.md:173). The table below is data, not a decision: it says
// what the contract says and nothing more.

// Code is a stable first-slice error code.
type Code string

// The seventeen stable codes of wire-contract.v1.md:155-171, in table order.
const (
	CodeBindingMissing         Code = "ERR-BINDING-MISSING"
	CodeBindingAmbiguous       Code = "ERR-BINDING-AMBIGUOUS"
	CodeModelSelectionHold     Code = "ERR-MODEL-SELECTION-HOLD"
	CodeGenerationStale        Code = "ERR-GENERATION-STALE"
	CodeCredentialUnavailable  Code = "ERR-CREDENTIAL-UNAVAILABLE"
	CodeCredentialWrongLane    Code = "ERR-CREDENTIAL-WRONG-LANE"
	CodeAuthRejected           Code = "ERR-AUTH-REJECTED"
	CodeDistributionRestricted Code = "ERR-DISTRIBUTION-RESTRICTED"
	CodeRouteUnavailable       Code = "ERR-ROUTE-UNAVAILABLE"
	CodeProtocolUnqualified    Code = "ERR-PROTOCOL-UNQUALIFIED"
	CodeProviderRejected       Code = "ERR-PROVIDER-REJECTED"
	CodeRateLimited            Code = "ERR-RATE-LIMITED"
	CodeStreamTerminalLost     Code = "ERR-STREAM-TERMINAL-LOST"
	CodeCancelled              Code = "ERR-CANCELLED"
	CodeUnsafeRetry            Code = "ERR-UNSAFE-RETRY"
	CodeFallbackNotAllowed     Code = "ERR-FALLBACK-NOT-ALLOWED"
	CodeCommitConflict         Code = "ERR-COMMIT-CONFLICT"
)

// F01 AMENDMENT PROPOSALS for wire-contract.v1.md's stable code table.
//
// Both gaps are named by the Q06 witness plan, which states them rather than
// filling them: census/Q06/first-capability-witness-plan.v1.md:208-211 (no
// admission-queue-full code exists, "and this plan does not invent one") and
// :300-311 (no ledger-busy-at-commit code exists), summarized at :344-345 as
// "No typed wire-contract error code for ledger-busy-at-commit or
// admission-queue-full is defined in the contracts read for this plan".
//
// F01 needs both codes to type the failures its own witnesses induce: the
// bounded admission queue at its bound (browser-host-admission.v1.md:130-136,
// rejection code queue_full) and a receipt commit that loses to a held writer
// transaction (operational-ledger-contract.v1.md section 6). The wave-2
// bridge join adds a third gap of the same kind: an inbound page message
// whose schema_version is not registered for its kind (internal/bridge
// envelope.go) had no stable code either. They are declared
// here with the classifications the F01 brief specifies, marked
// CodeStatusAmendmentProposal so no consumer can mistake them for frozen
// contract codes, and carried into the F01 join as a proposed amendment.
const (
	// CodeAdmissionQueueFull: phase validation, safe_after_backoff, transient.
	CodeAdmissionQueueFull Code = "ERR-ADMISSION-QUEUE-FULL"
	// CodeLedgerBusy: phase commit, reconcile_first, operator_attention.
	CodeLedgerBusy Code = "ERR-LEDGER-BUSY"
	// CodeContextSummaryFailed: a bounded context summary could not be produced.
	CodeContextSummaryFailed Code = "ERR-CONTEXT-SUMMARY-FAILED"
	// CodeBridgeUnknownSchema: phase validation, never, policy_hold.
	CodeBridgeUnknownSchema Code = "ERR-BRIDGE-UNKNOWN-SCHEMA"
)

// Phase is the error phase enum (wire-contract.v1.md:141).
type Phase string

const (
	// PhaseUnspecified is the zero value. It means no contract read by F01
	// assigns a phase to that code, not that the phase is irrelevant; the
	// classifier assigns one from the actual cause.
	PhaseUnspecified    Phase = ""
	PhaseValidation     Phase = "validation"
	PhaseRouting        Phase = "routing"
	PhaseCredential     Phase = "credential"
	PhaseTransport      Phase = "transport"
	PhaseProvider       Phase = "provider"
	PhaseStream         Phase = "stream"
	PhaseCommit         Phase = "commit"
	PhaseCancellation   Phase = "cancellation"
	PhaseReconciliation Phase = "reconciliation"
)

// Retryability is the retryability enum (wire-contract.v1.md:142).
type Retryability string

const (
	RetryNever              Retryability = "never"
	RetrySafeAfterBackoff   Retryability = "safe_after_backoff"
	RetryExplicitPolicyOnly Retryability = "explicit_policy_only"
	RetryReconcileFirst     Retryability = "reconcile_first"
	RetryUnknown            Retryability = "unknown"
)

// FallbackDisposition is the fallback enum (wire-contract.v1.md:143). F01
// registers no fallback edge, so FallbackNever and FallbackNotApplicable are
// the only values an F01 error carries.
type FallbackDisposition string

const (
	FallbackNever              FallbackDisposition = "never"
	FallbackExplicitPolicyOnly FallbackDisposition = "explicit_policy_only"
	FallbackNotApplicable      FallbackDisposition = "not_applicable"
)

// ResumptionDisposition is the resumption enum (wire-contract.v1.md:144).
type ResumptionDisposition string

const (
	ResumptionNone                 ResumptionDisposition = "none"
	ResumptionResumeExisting       ResumptionDisposition = "resume_existing"
	ResumptionReconcileBeforeRetry ResumptionDisposition = "reconcile_before_retry"
	ResumptionManual               ResumptionDisposition = "manual"
)

// Presentation is the presentation enum (wire-contract.v1.md:145).
type Presentation string

const (
	PresentationUnspecified        Presentation = ""
	PresentationUserAction         Presentation = "user_action"
	PresentationTransient          Presentation = "transient"
	PresentationPolicyHold         Presentation = "policy_hold"
	PresentationOperatorAttention  Presentation = "operator_attention"
	PresentationInternalDiagnostic Presentation = "internal_diagnostic"
)

// TypedError is the error shape every non-completed outcome carries
// (wire-contract.v1.md:138-150). It implements error so a leaf can wrap it
// with %w and recover it with errors.As.
type TypedError struct {
	Code         Code                  `json:"code"`
	Phase        Phase                 `json:"phase"`
	Retryability Retryability          `json:"retryability"`
	Fallback     FallbackDisposition   `json:"fallback"`
	Resumption   ResumptionDisposition `json:"resumption"`
	Presentation Presentation          `json:"presentation"`
	// Message is a redacted operator-safe summary. Raw response bodies,
	// credentials, and arbitrary transcript content are forbidden here.
	Message string `json:"message"`
	// UnderlyingCause is required, per wire-contract.v1.md:149. See the
	// contradiction note on ErrorEvent in messages.go for why it is nested
	// here rather than beside the error.
	UnderlyingCause UnderlyingCause `json:"underlying_cause"`
	// CauseType is the additive optional classification of the 2026-09-21
	// refusal-vocabulary amendment: a closed value from refusal_cause.go, or
	// omitted. It is never free text and never carries secret material.
	CauseType RefusalCause `json:"cause_type,omitempty"`
}

// Error renders the operator-safe summary. Only Code and Message are used:
// both are contractually redacted, so no formatting path can leak a cause
// detail that the classifier chose not to surface.
func (e TypedError) Error() string {
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

// UnderlyingCause is the required cause object (wire-contract.v1.md:149).
// Raw response bodies, credentials, and arbitrary transcript content are
// forbidden in every field.
type UnderlyingCause struct {
	// Source names the component or dependency that produced the cause.
	Source string `json:"source"`
	// Type is the bounded cause classification.
	Type    string `json:"type"`
	Message string `json:"message"`
	// Reason is the closed, stable code naming exactly which local validation
	// refused a request (for example tool_call_without_result). It is Gormlin's
	// own vocabulary, never provider or transcript text.
	Reason string `json:"reason,omitempty"`
	// ProviderStatus is a string because it carries either an HTTP status or
	// an app-server event class; the Codex app-server has no HTTP status
	// (wire-contract.v1.md:276-277).
	ProviderStatus    string `json:"provider_status,omitempty"`
	ProviderRequestID string `json:"provider_request_id,omitempty"`
	RetryAfterMS      *int64 `json:"retry_after_ms,omitempty"`
	// CauseChain is bounded by its producer. It is a chain of redacted cause
	// summaries, never nested raw provider payloads.
	CauseChain []string `json:"cause_chain,omitempty"`
	// ContextOverflow: provider-stated numbers of an ERR-CONTEXT-OVERFLOW (context_overflow.go).
	ContextOverflow *ContextOverflow `json:"context_overflow,omitempty"`
}
