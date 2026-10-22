package seam

import (
	"context"
	"net/http"
)

// ProviderAdapter dispatches one accepted command to one exact provider route.
// Implemented by internal/provider/anthropic (PMB-Q06-FIRST-ANTHROPIC-001) and
// internal/provider/codex (PMB-Q06-FASTFOLLOW-OPENAI-001).
//
// An adapter may not mint a new conversation identity, choose a different
// payer, or reclassify a failure; classification belongs to OutcomeClassifier
// (operation-envelope.v1.md:52-54). It may not silently become another route,
// account, model, mode, or an ambient environment credential
// (wire-contract.v1.md:209-216).
type ProviderAdapter interface {
	// BindingID is the exact model_binding_id this adapter serves. A caller
	// resolves the adapter by binding, never by provider name or map order.
	BindingID() OpaqueID

	// Dispatch performs the provider turn, emitting every stream event through
	// sink in sequence order. It returns the evidence the receipt needs.
	//
	// A returned error is transport/adapter failure. The typed classification
	// of that failure is the classifier's, not the adapter's: return the cause
	// and let internal/outcome type it.
	Dispatch(ctx context.Context, req DispatchRequest, sink StreamSink) (DispatchOutcome, error)
}

// DispatchOutcome is the evidence an adapter returns for the receipt.
type DispatchOutcome struct {
	// FinalAssistantReport is a qualified provider report item reference. Native
	// adapters require completed final_answer items and a successful turn.
	// Ordinary report selection belongs to the host working-turn authority.
	FinalAssistantReport *AssistantReportReference
	// AssistantContent preserves canonical part boundaries where the vendor
	// requires exact opaque continuation state. It is retained in working turns
	// before tools run, separately from presentation deltas; never raw wire JSON.
	AssistantContent *Content
	// Started is explicit for adapters with a preflight phase.
	Started         *bool
	Continuation    *ContinuationDecision
	Failure         *TypedError
	ProviderSession *ProviderSession
	Usage           *Usage
	Evidence        []Evidence
	// TerminalEventType is the terminal event the adapter emitted. The zero
	// value means no terminal event was ever framed, which is
	// ERR-STREAM-TERMINAL-LOST territory and never a success
	// (wire-contract.v1.md:89).
	TerminalEventType StreamEventType
	// StopReason is the provider-neutral reason this turn ended. A terminal
	// StopReasonToolUse means ToolCalls below is what the host must run next;
	// the adapter itself never runs a tool.
	StopReason StopReason
	// ToolCalls accumulates every ToolCall the provider issued this turn, in
	// emission order, when StopReason is StopReasonToolUse. Empty otherwise.
	ToolCalls []ToolCall
	// RequestAdjustments names each accepted setting or replayed-history item
	// the adapter did not send as accepted (request_adjustment.go).
	RequestAdjustments []RequestAdjustment
	// HostToolsWithheld is set when the adapter sent this request without
	// the host tool definitions because its context window cannot hold them.
	HostToolsWithheld *HostToolsWithheld
}

// StreamSink receives stream events in sequence order. Implemented by the
// message authority (internal/message) and observed by internal/shell through
// the bridge.
type StreamSink interface {
	// Emit delivers one event. A returned error means the event could not be
	// delivered; the caller must not treat a failed emit as a delivered one.
	Emit(ev StreamEvent) error
}

// CredentialResolver resolves exactly one credential reference for exactly one
// account and route class. Implemented by internal/credential/anthropic
// (CREDREF-Q06-ANTHROPIC-SUBSCRIPTION-001) and internal/credential/codex
// (CREDREF-Q06-OPENAI-CODEX-001).
//
// A reference is valid only for its exact account_id, route_type_id,
// route_instance_id, and execution mode policy; a subscription route may not
// accept a metered API credential as a fallback
// (provider-credential-reference-ownership.v1.md:58-60).
type CredentialResolver interface {
	// Reference is the opaque reference this resolver owns.
	Reference() CredentialReferenceID
	// Resolve returns a usable handle or a typed failure. Refresh is
	// account-scoped and serialized inside the implementation; a rotated token
	// commits its new generation before it is used
	// (provider-credential-reference-ownership.v1.md:52).
	Resolve(ctx context.Context) (CredentialHandle, error)
}

// CredentialHandle is credential evidence a caller can apply but never read.
//
// There is deliberately no String, GoString, MarshalJSON, or accessor that
// yields the secret: a handle cannot leak into a log, a receipt, or an error
// through ordinary formatting. Route-specific application is on the two
// narrower interfaces below, so an HTTP route cannot accidentally accept a
// process-environment credential or the reverse.
type CredentialHandle interface {
	// ReferenceID is the reference this handle was resolved from; it is the
	// only credential coordinate permitted in a receipt.
	ReferenceID() CredentialReferenceID
	// Generation is the durable credential generation observed at resolution.
	Generation() int64
	// AuthClass is the effective auth class proven by resolution. It proves
	// which credential lane was used and nothing about subscription allowance,
	// payer identity, or billing (operation-envelope.v1.md:79-81).
	AuthClass() AuthClass
}

// HTTPCredentialHandle applies subscription auth evidence to an outbound HTTP
// request. Used by the Anthropic subscription messages route.
type HTTPCredentialHandle interface {
	CredentialHandle
	// Apply sets the auth headers on req. It never returns the value it set.
	Apply(req *http.Request) error
}

// ProcessCredentialHandle supplies child-process environment for a stdio
// route. Used by the Codex app-server route, which selects its profile through
// CODEX_HOME.
type ProcessCredentialHandle interface {
	CredentialHandle
	// Env returns the environment entries to add to the child process. The
	// values are secret-bearing: they go to exec.Cmd.Env and nowhere else.
	Env() []string
}

// AuthClass is the effective auth class of a resolved credential
// (provider-credential-reference-ownership.v1.md:48).
type AuthClass string

const (
	AuthClassSubscriptionOAuth AuthClass = "subscription-oauth"
	AuthClassAPIKey            AuthClass = "api-key"
	AuthClassLocalPolicy       AuthClass = "local-policy"
	AuthClassDelegatedAccount  AuthClass = "delegated-account"
	AuthClassUnknown           AuthClass = "unknown"
)

// CredentialOutcome is a resolver outcome (provider-credential-reference-ownership.v1.md:50).
type CredentialOutcome string

const (
	CredentialResolved    CredentialOutcome = "resolved"
	CredentialRefreshed   CredentialOutcome = "refreshed"
	CredentialUnavailable CredentialOutcome = "unavailable"
	CredentialRejected    CredentialOutcome = "rejected"
	CredentialInvalidated CredentialOutcome = "invalidated"
)

// OutcomeClassifier is OWN-OUTCOME-CLASSIFIER-001, MessageOutcomeClassifier,
// implemented by internal/outcome. It alone owns retry, fallback, resumption,
// and presentation across providers (wire-contract.v1.md:21, 173;
// operation-envelope.v1.md:75-77).
type OutcomeClassifier interface {
	// Classify turns raw provider and transport evidence into the one typed
	// error the receipt and the operator surface will carry.
	Classify(ctx context.Context, ev ClassificationEvidence) TypedError
}

// ClassificationEvidence is the raw material a classifier reads. It is
// evidence, not a verdict: no field here is a classification.
type ClassificationEvidence struct {
	// Phase is where the failure was observed, when the observer knows.
	Phase Phase
	// Outcome is the terminal outcome observed so far.
	Outcome Outcome
	// Binding is the coordinate in play, when one was resolved.
	Binding *BindingCoordinate
	// TerminalEventType is the terminal stream event that was framed, or the
	// zero value when the stream ended without one.
	TerminalEventType StreamEventType
	Evidence          []Evidence
	Cause             *UnderlyingCause
}

// MessageStore is the durable message/conversation port. Implemented by
// internal/conversation over the internal/ledger handles; consumed by
// internal/message.
//
// GENERATION CAS SEMANTICS. The conversation authority owns the head and the
// generation (identity-coordinates.v1.md:31-33). A completed provider turn is
// not a new head until the canonical result commits, and a commit creates a
// new conversation_head_id and increments the generation atomically with the
// result receipt (identity-coordinates.v1.md:49-52). No implementation here
// may merge, overwrite, or replay on a stale head.
type MessageStore interface {
	// LoadTranscript returns the durable transcript plus the exact head and
	// generation a caller must echo back on its next send.
	LoadTranscript(ctx context.Context, conversationID OpaqueID) (Transcript, error)

	// EnsureStandingMain resolves or creates the standing route's conversation.
	// Explicit New/Promote may change its target under independent route CAS;
	// see conversation-workflow.v1.md. Normal sends only advance its head.
	EnsureStandingMain(ctx context.Context) (Conversation, error)

	// CommitCompleted commits a completed result and its receipt in one
	// transaction and mints the new head.
	//
	// CAS: res.ConversationHeadID and res.ConversationGeneration carry the
	// PRE-COMMIT head and generation the caller validated at acceptance. The
	// store compares them against the durable row; on mismatch it commits
	// nothing and returns a TypedError with CodeCommitConflict. On match it
	// mints a new head, increments the generation, writes the receipt in the
	// same transaction, and returns both in Commit. The caller then stamps
	// Commit's values onto the Result it emits, which is why the wire
	// contract's "committed head for completed" is true only after this
	// returns.
	// input is the original accepted user content, never assembled history or
	// tool continuation content. It is persisted separately from diagnostics.
	CommitCompleted(ctx context.Context, res Result, rec Receipt, input Content) (Commit, error)

	// CommitPartial commits an honest non-completed assistant row and its
	// terminal receipt while advancing the head, so the next send receives the
	// retained work as ordinary history. res.Outcome and res.Error stay factual.
	CommitPartial(ctx context.Context, res Result, rec Receipt, input Content) (Commit, error)

	// RecordReceipt durably records a receipt that does NOT advance the head:
	// every failed, cancelled, held, or uncertain outcome, and a commit
	// conflict that retains provider evidence without advancing the local head
	// (operation-envelope.v1.md:59). Receipts are immutable once written.
	RecordReceipt(ctx context.Context, rec Receipt) error
}
