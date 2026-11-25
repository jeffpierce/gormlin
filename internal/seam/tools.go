package seam

import (
	"encoding/json"
	"time"
)

// ONE canonical internal message shape used by runner,
// bridge, transcript and the tool loop; provider shaping happens ONLY inside
// adapters. Everything in this file is that canonical tool-call shape.
// ContentBlock.Parts (a tool_use or tool_result block carrying a *ToolCall or
// *ToolResult) is the only shape the runner, bridge, and transcript
// ever see; a provider adapter translates to/from its own wire format at the
// boundary and never leaks a provider-native tool payload past this package.

// ToolCall is one provider-issued request to invoke a tool, carried inside a
// tool_use ContentBlock (ContentBlockToolUse).
type ToolCall struct {
	// ID correlates this invocation with ToolResult.ToolCallID. Preserve a
	// supplied provider ID; when the protocol supplies none, allocate an opaque
	// host ID once while decoding and mark IDSourceHost. Never derive it from
	// order or present a host ID as ProviderItemID.
	ID OpaqueID `json:"id"`
	// Empty preserves the historical provider-supplied identity convention.
	IDSource ToolCallIDSource `json:"id_source,omitempty"`
	// Name is the exact tool name as advertised in ToolDefinition.Name.
	Name string `json:"name"`
	// Arguments is the provider-supplied argument payload, opaque to this
	// package. It is never a raw provider response body.
	Arguments json.RawMessage `json:"arguments"`
	// Action and Target are the bounded Go-side operator summary. Old rows may
	// omit them; transcript projection derives them from Arguments.
	Action string `json:"action,omitempty"`
	Target string `json:"target,omitempty"`
	// Index is the block's position among the tool calls emitted for one
	// turn, for callers that need call order without parsing IDs.
	Index int `json:"index"`
}

type ToolCallIDSource string

const (
	ToolCallIDProvider ToolCallIDSource = "provider"
	ToolCallIDHost     ToolCallIDSource = "host"
)

// ToolCallIdentity is used at the adapter boundary, once per decoded call.
func ToolCallIdentity(providerID string) (OpaqueID, ToolCallIDSource) {
	if providerID != "" {
		return OpaqueID(providerID), ToolCallIDProvider
	}
	return NewOpaqueID(), ToolCallIDHost
}

// ToolResult is the observed outcome for one ToolCall, carried inside a
// tool_result ContentBlock (ContentBlockToolResult).
type ToolResult struct {
	// ToolCallID matches the ToolCall.ID this result answers.
	ToolCallID OpaqueID `json:"tool_call_id"`
	// Content is the canonical structured result content. It is never a raw
	// provider response body and never enters diagnostics by default.
	Content Content `json:"content"`
	// IsError reports whether the tool invocation itself failed; Content
	// still carries whatever error detail the tool produced.
	IsError bool `json:"is_error"`
	// DurationMS is the observed duration of this invocation, when supplied.
	// Absent remains unknown; adapters do not invent zero for missing timing.
	DurationMS *int64 `json:"duration_ms,omitempty"`
	// StartedAt and CompletedAt are when the host began and finished running
	// this invocation (UTC). Stream frames are in-process and end with the
	// process, so these are what a saved row shows after a restart. Old records
	// omit them; readers fall back to the frame times or show none.
	StartedAt         *time.Time             `json:"started_at,omitempty"`
	CompletedAt       *time.Time             `json:"completed_at,omitempty"`
	StructuredContent json.RawMessage        `json:"structured_content,omitempty"`
	Metadata          json.RawMessage        `json:"metadata,omitempty"`
	OriginalResult    *ToolResultArtifactRef `json:"original_result,omitempty"`
	// EndTurn asks the provider route to end the agent turn after this result is
	// delivered (the plan tool). In-process only; never part of the canonical record.
	EndTurn bool `json:"-"`
}

// StampTiming records the invocation's own start, finish and duration, filling
// only what the handler did not already supply.
func (r *ToolResult) StampTiming(started time.Time, elapsed time.Duration) {
	if r.StartedAt == nil {
		at := started.UTC()
		r.StartedAt = &at
	}
	if r.CompletedAt == nil {
		at := started.Add(elapsed).UTC()
		r.CompletedAt = &at
	}
	if r.DurationMS == nil {
		ms := elapsed.Milliseconds()
		r.DurationMS = &ms
	}
}

// ToolDefinition is what the host advertises to a provider as one callable
// tool. Provider adapters translate it to their own wire schema; this shape
// never carries a provider-native format.
type ToolDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// InputSchema is the JSON Schema for the tool's arguments, opaque to this
	// package.
	InputSchema json.RawMessage `json:"input_schema"`
}

// StopReason is why a dispatch turn ended. It is the provider-neutral
// classification a host uses to decide whether to run tools, continue, or
// stop; an adapter maps its own provider's stop signal onto this enum and
// never invents a fifth value.
type StopReason string

const (
	// StopReasonEndTurn is an ordinary completed turn with no pending tool
	// calls.
	StopReasonEndTurn StopReason = "end_turn"
	// StopReasonToolUse means the provider wants one or more tools run
	// before the turn can continue; DispatchOutcome.ToolCalls carries them.
	StopReasonToolUse StopReason = "tool_use"
	// StopReasonMaxTokens means the turn ended because a token limit was
	// reached, not because the provider chose to stop.
	StopReasonMaxTokens StopReason = "max_tokens"
	// StopReasonCancelled means the turn was cancelled by the caller.
	StopReasonCancelled StopReason = "cancelled"
	// StopReasonError means the turn ended on a transport or provider error.
	StopReasonError StopReason = "error"
)
