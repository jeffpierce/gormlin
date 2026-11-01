/**
 * Shared wire-detail types split out of schemas.ts to keep the envelope
 * declarations readable. Stream deltas stay discriminated by StreamEventType;
 * transcript, cancellation, and bridge error payloads are compact shapes.
 */
import type { ConversationId, CorrelationId, ErrorCode, HeadId } from './schemas';
import type { RefusalCause } from './refusalCause';

export type { RefusalCause } from './refusalCause';

// --- (2) Stream delta payloads, discriminated by event_type ---
// wire-contract.v1.md "Tool event payloads": tool.started
// {tool_call_id, name, arguments}; tool.progress {tool_call_id, note};
// tool.completed {tool_call_id, result | error (exactly one), duration_ms}.
// Error.content additively preserves ordered content on failed calls.
// content.delta / reasoning.delta carry {text}. The lifecycle markers
// (message.started / .completed / .failed / .cancelled) carry no payload
// shape frozen by the contract read for this file, so their delta stays an
// opaque record rather than an invented shape.

export interface ContentDeltaPayload { readonly text: string }
export interface ReasoningDeltaPayload { readonly text: string }
export interface ToolStartedPayload { readonly tool_call_id: string; readonly name: string; readonly arguments: unknown; readonly action?: string; readonly target?: string; readonly status?: boolean }
export interface ToolProgressPayload { readonly tool_call_id: string; readonly note: string; readonly status?: boolean }
export interface ToolCompletedPayload {
  readonly tool_call_id: string; readonly result: unknown | null;
  readonly error: { readonly code: string; readonly message: string; readonly content?: unknown } | null; readonly duration_ms: number | null;
  readonly status?: boolean;
  readonly is_error?: boolean; readonly result_metadata?: unknown; readonly structured_content?: unknown; readonly original_result?: unknown;
}
export type OpaqueLifecycleDelta = Readonly<Record<string, unknown>>;

export type StreamDelta =
  | { readonly event_type: 'message.started'; readonly delta: OpaqueLifecycleDelta }
  | { readonly event_type: 'content.delta'; readonly delta: ContentDeltaPayload }
  | { readonly event_type: 'reasoning.delta'; readonly delta: ReasoningDeltaPayload }
  | { readonly event_type: 'tool.started'; readonly delta: ToolStartedPayload }
  | { readonly event_type: 'tool.progress'; readonly delta: ToolProgressPayload }
  | { readonly event_type: 'tool.completed'; readonly delta: ToolCompletedPayload }
  | { readonly event_type: 'message.completed'; readonly delta: OpaqueLifecycleDelta }
  | { readonly event_type: 'message.failed'; readonly delta: OpaqueLifecycleDelta }
  | { readonly event_type: 'message.cancelled'; readonly delta: OpaqueLifecycleDelta };

// --- (3) Remaining small reply/entry shapes ---

/** TranscriptEntry per internal/seam/ports.go:232-246. ports.go itself calls
 * this shape an F01 PROPOSAL, not a frozen contract shape: "no contract
 * freezes a transcript row." Carried here with the same caveat. */
export interface TranscriptEntryWire {
  readonly message_id: string; readonly message_generation: number;
  /** Exact terminal operation owning the assistant message, when retained. */
  readonly operation_id?: string;
  /** Durable conversation generation; optional for pre-amendment replies. */
  readonly conversation_generation?: number;
  readonly input: unknown; // Content shape not read for this file.
  readonly response: unknown | null;
  readonly outcome: string; // Outcome type not read for this file.
  readonly receipt_id: string; readonly created_at: string;
  /** Canonical accepted input time, absent on legacy rows without a unique operation link. */
  readonly accepted_at?: string;
}
export interface TranscriptLoadReplyPayload {
  readonly conversation_id: ConversationId; readonly head_id: HeadId; readonly generation: number;
  readonly standing_agent_id: string; readonly messages: readonly TranscriptEntryWire[];
}
export interface MessageCancelReplyPayload {
  readonly target_operation_id: string;
  readonly outcome: 'cancelled_before_start' | 'completed_before_cancel' | 'effect_unobserved';
}
export interface BridgeErrorPayload {
  readonly code: ErrorCode; readonly message: string; readonly correlation_id: CorrelationId;
  readonly schema_version_seen: string; readonly kind_seen: string;
  /**
   * Additive optional refusal classification (wire-contract.v1.md, "Refusal
   * cause vocabulary"). Absent means unclassified: render the code instead.
   * Narrow an untrusted value with asRefusalCause before using it.
   */
  readonly cause_type?: RefusalCause;
}
