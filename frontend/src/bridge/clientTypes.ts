/**
 * The host client's declared surface and its smallest shared helpers, split out of
 * client.ts when the 2026-09-22 Claude Code setup family took that file past the
 * 300-line house bound. It is a declaration-boundary split and nothing else: every
 * name here is re-exported from './client', so no consumer changes, and no
 * behavior moved with it.
 *
 * `HostClient` itself stays in client.ts, because it is composed from the
 * ReturnType of every request family that file already imports to build one.
 */
import type { FlatEnvelope, Transport } from './transport';
import type { OperationTracker } from './sequence';
import type { HostReadyPayload } from './schemas';
import type { HostReadyWorkCounts } from './generated/hostEvents.gen';
import type { ActiveWorkItem } from './generated/globalWork.gen';
import type { HostBinding } from './hostBindingWire';
import type { ConversationScope } from './conversationInboxClient';
import type { BindingIntent } from './generated/expectedBinding.gen';
import type { RefusalCause } from './refusalCause';
import type { MessageCancelReply, TranscriptPage } from './generated/wireDetail.gen';
import type { BrowserAnswerForward } from './generated/browserAnswerPrime.gen';
import type { RouteModelChoice } from './routeModelChoiceClient';

export type JsonObject = Record<string, unknown>;

/** The global-work summary as the page holds it: the ready counts plus the
 * qualified snapshot the page merges in from the global work read. */
export type PageWorkCounts = HostReadyWorkCounts & {
  readonly as_of?: string; readonly scope?: string; readonly completeness?: string;
  readonly operations?: readonly ActiveWorkItem[];
};
/** Host ready as the page holds it: the wire payload, with page-branded bindings
 * and the merged work counts, plus the standing conversation coordinates. */
export type HostReady = Omit<HostReadyPayload, 'bindings' | 'global_work_counts'> & {
  bindings: ReadonlyArray<HostBinding>;
  global_work_counts?: PageWorkCounts;
  standing_agent_id: string;
  conversation_id: string;
  conversation_head_id: string;
  conversation_generation: number;
};
export type Accepted = JsonObject & { operation_id: string; command_id: string; message_id: string };
export type CancelReply = MessageCancelReply;
export type TranscriptReply = TranscriptPage;
/** One gormlin.bridge.error.v1 reply as delivered to subscribeErrors. */
export type BridgeErrorReply = { schema_version: string; correlation_id: string; payload: JsonObject };
export type SendInput = {
  readonly input: unknown;
  readonly execution_mode: 'ordinary' | 'native_agent'; readonly stream: boolean;
  readonly client_capabilities?: JsonObject; readonly message_generation?: number;
  readonly config_revision?: string | number | null;
  /** Qualified host-observed choice revision; omitted when the choice was not observed. */
  readonly model_choice_revision?: number;
  /** Explicit controller scope. The boot-only fallback uses legacy ready coordinates. */
  readonly scope?: ConversationScope; readonly browser_answer_forward?: BrowserAnswerForward;
} & ({ readonly model_binding_id: string; readonly expected_binding: BindingIntent; readonly route_model?: never }
  | { readonly route_model: RouteModelChoice; readonly model_binding_id?: never; readonly expected_binding?: never });
/**
 * cause_type is the host's own closed classification of a refusal
 * (closed vocabulary). It is carried through from the
 * gormlin.bridge.error.v1 payload so a surface can render one glyph+word for a
 * refusal instead of parsing a message string; an absent value means unclassified
 * and the caller falls back to the code.
 */
export type BridgeFailure = {
  readonly code: string; readonly correlation_id: string | null;
  readonly schema_version: string; readonly message: string;
  readonly cause_type?: RefusalCause; readonly cause?: unknown;
  readonly delivery?: 'unsent' | 'uncertain';
};
export type HostClientOptions = { readonly timeoutMs?: number; readonly transport?: Transport; readonly tracker?: OperationTracker };

export const isObject = (value: unknown): value is JsonObject =>
  typeof value === 'object' && value !== null && !Array.isArray(value);
export const stringValue = (value: unknown): string | undefined =>
  typeof value === 'string' && value.length > 0 ? value : undefined;
export const numberValue = (value: unknown): number | undefined =>
  typeof value === 'number' && Number.isInteger(value) ? value : undefined;
export function failure(code: string, schema_version: string, correlation_id: string | null, message: string, cause?: unknown): BridgeFailure {
  return { code, schema_version, correlation_id, message, ...(cause === undefined ? {} : { cause }) };
}
export function noHost(schema_version: string, correlation_id: string | null = null): BridgeFailure {
  return failure('no-host', schema_version, correlation_id, 'The native Gormlin host is unavailable.');
}
export function mintId(): string {
  if (typeof globalThis.crypto?.randomUUID !== 'function') throw failure('crypto-unavailable', 'gormlin.bridge.v1', null, 'crypto.randomUUID is unavailable.');
  return globalThis.crypto.randomUUID();
}

export type { FlatEnvelope, Transport, OperationTracker };

/** Identity-only snapshots. Submitted means local submission, not acceptance. */
export type RequestObservation = Readonly<{
  correlation_id: string; schema_version: string; epoch: number; kind: string;
  delivery: 'unsent' | 'submitted' | 'uncertain' | 'accepted' | 'replied';
  command_id?: string; message_id?: string; message_generation?: number;
  conversation_id?: string; operation_id?: string; frame_cursor?: number;
  host_incarnation?: string; failure_code?: string;
}>;

/** Evidence supplied by exact reconciliation or the pending request owner. */
export type BookmarkOutcome = Readonly<{ delivery: 'unsent' | 'replied' } | { delivery: 'accepted'; operation_id: string }>;
