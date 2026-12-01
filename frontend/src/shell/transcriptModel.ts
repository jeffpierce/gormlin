// Row model fed to the Transcript component. The Transcript renders
// user/assistant messages with text, thinking, and opaque tool-call segments;
// this module owns the opaque payload type (ShellToolCall) plus the mapping
// from bridge wire shapes to rows. It has no React and no bridge imports, so
// both the Layout and the host hook can share it without a cycle.

import type { TranscriptChronology, TranscriptMessage, TranscriptTextSegment } from './Transcript';
import type { ConversationNotice } from '../bridge/generated/conversationNotice.gen';
import { typedFailureDetails, type TypedFailureCause, type TypedFailureReferences } from './typedFailureDetails';
import { artifactImageSrc, contentText, originalResultRef, resultBlocks, resultMetadata, structuredResultContent } from './transcriptToolResultParsing';
import type { ToolResultArtifactRef, ToolResultBlock } from './transcriptToolResultTypes';
export { artifactImageSrc, contentText, originalResultRef, resultBlocks, resultMetadata, structuredResultContent } from './transcriptToolResultParsing';
export type { ToolResultArtifactRef, ToolResultBlock } from './transcriptToolResultTypes';

/** Opaque tool-call payload rendered by the Layout's renderToolCall slot.
 * A typed-error row carries a stable seam code (internal/seam/errors.go);
 * an outcome row carries a terminal outcome word from the result event; a
 * live-tool-call row carries one tool invocation as it is actually observed
 * arriving over the stream — tool.started mints it at 'running', tool.progress
 * updates `note` in place, tool.completed flips `status` to 'done' | 'error'
 * and a lost/terminal stream marks it 'unobserved' without claiming remote failure.
 * with whatever the event actually carried (never an invented result). */
export type ShellToolCall =
  | { readonly kind: 'palace-context-notice'; readonly message: string }
  | { readonly kind: 'typed-error'; readonly code: string; readonly message: string; readonly causeType?: string; readonly cause?: TypedFailureCause; readonly references?: TypedFailureReferences; readonly historical?: boolean; readonly occurrences?: ConversationNotice['occurrences'] }
  | { readonly kind: 'outcome'; readonly outcome: string; readonly detail: string; readonly historical?: boolean; readonly error?: NonNullable<ReturnType<typeof typedErrorOf>> }
  | {
      readonly kind: 'live-tool-call';
      readonly toolCallId: string;
      readonly name: string;
      readonly arguments: unknown;
      readonly action?: string;
      readonly target?: string;
      readonly statusCard?: boolean;
      readonly status: 'running' | 'done' | 'error' | 'unobserved';
      readonly note?: string;
      readonly result?: string;
      readonly errorMessage?: string;
      readonly durationMs?: number;
      /** The host frames' own times: when tool.started and tool.completed were recorded (never the turn's accepted time). */
      readonly startedAt?: string;
      readonly completedAt?: string;
      readonly navigationReceipt?: BrowserNavigationReceiptSummary;
      readonly resultMetadata?: unknown;
      readonly originalResult?: ToolResultArtifactRef;
      readonly structuredContent?: unknown;
      /** Image/json content blocks observed on tool.completed's result, if
       * any (resultBlocks() below). Never fabricated: absent/empty when the
       * result carried none. */
      readonly blocks?: readonly ToolResultBlock[];
      /** Set on a result a saved-history page shortened: the history item to read back whole (historyResultExpand.ts). */
      readonly historyRef?: { readonly conversationId: string; readonly entryId: string };
    };

export interface BrowserNavigationReceiptSummary {
  readonly operationId: string;
  readonly action: 'navigate' | 'back' | 'forward' | 'reload' | 'stop';
  readonly outcome: 'issued' | 'effect_interrupted' | 'rejected';
}

export type ShellMessage = TranscriptMessage<ShellToolCall> & { readonly notice?: ConversationNotice };

export function withChronology(row: ShellMessage, chronology: TranscriptChronology): ShellMessage {
  return { ...row, chronology };
}

let rowCounter = 0;

/** Mint a DOM-safe unique row id. crypto.randomUUID exists in the WebView2
 * host; the counter fallback keeps vite dev (older contexts) working. */
export function mintRowId(prefix: string): string {
  rowCounter += 1;
  if (typeof globalThis.crypto?.randomUUID === 'function') {
    return `${prefix}-${globalThis.crypto.randomUUID()}`;
  }
  return `${prefix}-${Date.now()}-${rowCounter}`;
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function receiptCandidate(value: unknown): Record<string, unknown> | null {
  if (isObject(value)) return value;
  if (typeof value !== 'string') return null;
  try { return isObject(JSON.parse(value)) ? JSON.parse(value) as Record<string, unknown> : null; } catch { return null; }
}

/** Recognize only the structured browser navigation receipt emitted by the
 * browser tool. Ordinary tool JSON and assistant text stay untouched. */
export function browserNavigationReceipt(value: unknown): BrowserNavigationReceiptSummary | undefined {
  const candidates: unknown[] = [value];
  if (isObject(value) && Array.isArray(value.blocks)) {
    for (const block of value.blocks) {
      // The native browser receipt is canonicalized as a text block in the
      // durable tool_result content, even though the provider-side result
      // block may have been JSON. This remains bounded to tool-result block
      // content; a receipt is its operation id, action and outcome.
      if (isObject(block) && (block.type === 'json' || block.type === 'text')) candidates.push(block.text);
    }
  }
  for (const candidate of candidates) {
    const row = receiptCandidate(candidate); if (row === null) continue;
    const operationId = typeof row.operation_id === 'string' ? row.operation_id : '';
    const action = row.action; const outcome = row.outcome;
    if (operationId === '' || !['navigate', 'back', 'forward', 'reload', 'stop'].includes(action as string)
      || !['issued', 'effect_interrupted', 'rejected'].includes(outcome as string)) continue;
    return { operationId, action: action as BrowserNavigationReceiptSummary['action'], outcome: outcome as BrowserNavigationReceiptSummary['outcome'] };
  }
  return undefined;
}

/** Read a typed error's operator text and bounded, backend-redacted detail. */
export function typedErrorOf(value: unknown): { code: string; message: string; causeType?: string; causeDetail?: string; cause?: TypedFailureCause; references?: TypedFailureReferences } | null {
  if (!isObject(value)) return null;
  const envelope = isObject(value.error) ? value : null;
  const error = envelope === null ? value : envelope.error as Record<string, unknown>;
  const code = typeof error.code === 'string' ? error.code : '';
  if (code === '') return null;
  const message = typeof error.message === 'string' ? error.message : '';
  const details = typedFailureDetails(envelope ?? error, error);
  return { code, message, ...details };
}

export function userRow(text: string): ShellMessage {
  const id = mintRowId('user');
  return { id, role: 'user', segments: [{ kind: 'text', id: `${id}-t`, text }] };
}

export function assistantTextRow(text: string): ShellMessage {
  const id = mintRowId('assistant');
  return { id, role: 'assistant', segments: [{ kind: 'text', id: `${id}-t`, text }] };
}
/** One typed failure as a transcript row: rendered by the Layout as a
 * ToolCallRow in the failed state, never dropped silently. */
export function typedErrorRow(code: string, message: string, causeType?: string, cause?: TypedFailureCause, references?: TypedFailureReferences): ShellMessage {
  const id = mintRowId('err');
  return {
    id,
    role: 'assistant',
    segments: [{ kind: 'tool-call', id: `${id}-tc`, toolCall: { kind: 'typed-error', code, message, ...(causeType ? { causeType } : {}), ...(cause ? { cause } : {}), ...(references ? { references } : {}) } }],
  };
}

export function outcomeRow(outcome: string, detail: string, historical = false, error?: NonNullable<ReturnType<typeof typedErrorOf>>): ShellMessage {
  const id = mintRowId('outcome');
  return {
    id,
    role: 'assistant',
    segments: [{ kind: 'tool-call', id: `${id}-tc`, toolCall: { kind: 'outcome', outcome, detail, historical, ...(error ? { error } : {}) } }],
  };
}

export function palaceContextNoticeRow(message: string): ShellMessage {
  const id = mintRowId('palace-notice');
  return { id, role: 'assistant', segments: [{ kind: 'tool-call', id: `${id}-tc`, toolCall: { kind: 'palace-context-notice', message } }] };
}

/** One tool call as its own row, minted the moment tool.started is actually
 * observed — sibling constructor to typedErrorRow/outcomeRow. Never a
 * fabricated placeholder: this is called only from the tool.started branch. */
export function liveToolCallRow(toolCallId: string, name: string, args: unknown, statusCard = false, action?: string, target?: string): ShellMessage {
  const id = mintRowId('tool');
  return {
    id,
    role: 'assistant',
    segments: [{
      kind: 'tool-call',
      id: `${id}-tc`,
        toolCall: { kind: 'live-tool-call', toolCallId, name, arguments: args,
          ...(action === undefined ? {} : { action }), ...(target === undefined ? {} : { target }), statusCard, status: 'running' },
    }],
  };
}

/** Computer-use calls remain in retained host data but are hidden from the
 * operator transcript; the global status bar and agent report carry the UI. */
export function isComputerUseTool(name: string): boolean { return name === 'computer_use'; }

/** The pending assistant row minted on message.started — empty segments,
 * filled in place as content.delta / reasoning.delta arrive. Never rendered
 * with fabricated text; it appears only because the first stream event did. */
export function pendingAssistantRow(): ShellMessage {
  return { id: mintRowId('assistant'), role: 'assistant', segments: [] };
}

/** Append (or start) the message's trailing live text segment. Deltas that
 * follow an interruption (a thinking or tool-call segment in between) start
 * a fresh text segment rather than resuming a stale one. */
export function appendTextDelta(message: ShellMessage, text: string): ShellMessage {
  const last = message.segments[message.segments.length - 1];
  if (last !== undefined && last.kind === 'text') {
    const updated = { ...last, text: last.text + text };
    return { ...message, segments: [...message.segments.slice(0, -1), updated] };
  }
  const id = mintRowId('text');
  return { ...message, segments: [...message.segments, { kind: 'text', id, text }] };
}

export type ProviderTextPhase = 'commentary' | 'partial_answer' | 'final_answer';

export function appendProviderTextDelta(message: ShellMessage, text: string, itemId: string, phase?: ProviderTextPhase): ShellMessage {
  const segments = message.segments;
  let index = segments.length - 1;
  while (index >= 0 && segments[index].kind === 'text' && (segments[index] as TranscriptTextSegment).providerItemId === itemId) index--;
  const match = index + 1;
  if (itemId !== '' && match < segments.length && segments[match].kind === 'text'
      && (segments[match] as TranscriptTextSegment).providerItemId === itemId) {
    const current = segments[match] as TranscriptTextSegment;
    const updated = { ...current, text: current.text + text, providerPhase: phase ?? current.providerPhase };
    return { ...message, segments: [...segments.slice(0, match), updated, ...segments.slice(match + 1)] };
  }
  if (itemId === '' && phase === undefined) {
    const last = segments[segments.length - 1];
    if (last?.kind === 'text' && !last.providerItemId) return appendTextDelta(message, text);
  }
  const id = mintRowId('text');
  return { ...message, segments: [...segments, { kind: 'text', id, text, providerItemId: itemId || undefined, providerPhase: phase }] };
}

export function observeProviderTextPhase(message: ShellMessage, itemId: string, phase: ProviderTextPhase): ShellMessage {
  if (itemId === '') return message;
  let changed = false;
  const segments = message.segments.map((segment) => {
    if (segment.kind !== 'text' || (segment as TranscriptTextSegment).providerItemId !== itemId) return segment;
    changed = true;
    return { ...segment, providerPhase: phase };
  });
  return changed ? { ...message, segments } : message;
}

/** Append (or start) the message's trailing live thinking segment. Same
 * contiguity rule as appendTextDelta. */
export function appendThinkingDelta(message: ShellMessage, text: string): ShellMessage {
  const last = message.segments[message.segments.length - 1];
  if (last !== undefined && last.kind === 'thinking') {
    const updated = { ...last, text: last.text + text };
    return { ...message, segments: [...message.segments.slice(0, -1), updated] };
  }
  const id = mintRowId('thinking');
  return { ...message, segments: [...message.segments, { kind: 'thinking', id, text }] };
}

export { mergeLiveToolCallStart, withLiveToolCallNote, withLiveToolCallOutcome } from './transcriptLiveToolCall';
export { entryRows } from './transcriptCanonical';
