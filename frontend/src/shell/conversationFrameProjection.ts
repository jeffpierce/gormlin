import type { ConversationFrame } from '../bridge/conversationWire';
import { Schema } from '../bridge/schemas';
import type { ComposerOperationState } from './composerTypes';
import { appendInboxFrame, missingInboxFrameRows, workingResponseContent } from './transcriptInbox';
import type { InboxItem } from '../bridge/conversationInboxRequests';
import { inboxInputRows } from './transcriptInboxInput';
import { contentRows, responseRows, transcriptProvenance } from './transcriptCanonical';
import {
  appendProviderTextDelta, observeProviderTextPhase, appendThinkingDelta, browserNavigationReceipt, contentText, liveToolCallRow, outcomeRow,
  pendingAssistantRow, resultBlocks, resultMetadata, originalResultRef, structuredResultContent, typedErrorOf, typedErrorRow,
  isComputerUseTool,
  mergeLiveToolCallStart, withLiveToolCallNote, withLiveToolCallOutcome, type ShellMessage,
} from './transcriptModel';
import type { TranscriptChronology } from './Transcript';
import { appliedAgentDefinition } from './AppliedAgentInstructions';
import { hasLaterCompletedBaseline, joinCommittedEvidence, mergeChronologyGroups } from './conversationFrameChronology';
import { computerUseFrameScopes, computerUsePresentation, hasComputerUseWork } from './computerUsePresentation';
import { streamTextDeltas } from './conversationStreamDelta';
import { withGeneratedImages } from './generatedImage';
import { CONTEXT_NOTICE_SCHEMA, contextNoticeRow, contextNoticeRows } from './contextOverflowNotice';

export interface ProjectedOperation {
  readonly operationId: string;
  readonly state: ComposerOperationState;
  readonly bindingId: string;
  readonly commandId: string;
}
export interface ConversationProjection {
  readonly messages: readonly ShellMessage[];
  readonly operations: readonly ProjectedOperation[];
  readonly committedHead: { readonly head_id: string; readonly generation: number } | null;
}
type ObjectValue = Record<string, unknown>;
const object = (value: unknown): ObjectValue =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as ObjectValue : {};
const string = (value: unknown): string => typeof value === 'string' ? value : '';

function payload(frame: ConversationFrame): ObjectValue {
  const outer = object(frame.payload);
  return outer.payload === undefined ? outer : object(outer.payload);
}

function frameChronology(frames: readonly ConversationFrame[], operationID: string): TranscriptChronology {
  const accepted = frames.find((frame) => frame.schema_version === 'gormlin.message.accepted.v1');
  const stamped = accepted?.created_at !== '' ? accepted : frames.find((frame) => frame.created_at !== '');
  const acceptedPayload = accepted === undefined ? {} : payload(accepted);
  const causal = object(acceptedPayload.causal);
  // A turn restored from its transcript result line has no accepted frame; the
  // result still names the generation it was accepted at.
  const result = frames.find((frame) => frame.schema_version === 'gormlin.message.result.v1');
  const generationValue = acceptedPayload.expected_conversation_generation ?? causal.conversation_generation
    ?? (result === undefined ? undefined : payload(result).conversation_generation);
  const generation = typeof generationValue === 'number' && Number.isFinite(generationValue) ? generationValue : undefined;
  return { groupId: `retained:${operationID}`, operationId: operationID, createdAt: stamped?.created_at ?? '', generation,
    sequence: accepted?.conversation_sequence ?? frames[0]?.conversation_sequence, source: 'retained', hostMessageId: typeof acceptedPayload.message_id === 'string' ? acceptedPayload.message_id : undefined,
    provenance: transcriptProvenance(acceptedPayload.provenance),
    agentDefinition: acceptedPayload.state === 'accepted' ? appliedAgentDefinition(acceptedPayload.accepted_agent_definition) : undefined };
}

function stableRows(rows: readonly ShellMessage[], prefix: string, chronology: TranscriptChronology): ShellMessage[] {
  return rows.map((row, index) => ({
    ...row, id: `${prefix}-${index}`, chronology,
    segments: row.segments.map((segment, part) => ({ ...segment, id: `${prefix}-${index}-${part}` })),
  }));
}
function historicalFailure(row: ShellMessage): ShellMessage {
  return { ...row, segments: row.segments.map((segment) => segment.kind === 'tool-call' && (segment.toolCall.kind === 'typed-error'
    || segment.toolCall.kind === 'outcome' && segment.toolCall.outcome === 'failed')
    ? { ...segment, toolCall: { ...segment.toolCall, historical: true } } : segment) };
}
function terminalState(value: unknown): ComposerOperationState {
  switch (value) {
    case 'completed': case 'cancelled': case 'failed': case 'held': case 'interrupted': return value;
    default: return 'failed';
  }
}

function nativeAbandonEvidence(frame: ConversationFrame, operationID: string): { readonly valid: boolean; readonly payload: ObjectValue } {
  const value = payload(frame);
  const context = object(value.context);
  const generation = value.generation;
  const valid = frame.operation_id === operationID
    && string(value.command_id) !== '' && string(value.receipt_id) !== '' && string(value.action_operation_id) !== ''
    && string(value.operation_id) === frame.operation_id && string(value.conversation_id) === frame.conversation_id
    && string(value.head_id) !== '' && typeof generation === 'number' && Number.isSafeInteger(generation) && generation >= 0
    && value.outcome === 'abandoned_unobserved' && value.remote_outcome === 'unobserved'
    && string(context.operation_id) === string(value.operation_id)
    && string(context.conversation_id) === string(value.conversation_id)
    && string(context.head_id) === string(value.head_id)
    && context.generation === generation
    && typeof context.authority === 'object' && context.authority !== null && !Array.isArray(context.authority)
    && string(context.credential_source) !== '';
  return { valid, payload: value };
}

/** Project one operation in isolation. Text equality is never an identity or
 * dedupe signal: two requests or two text blocks may intentionally be equal. */
function operationRows(frames: readonly ConversationFrame[], activeHostOperations: ReadonlySet<string>,
  observedComputerCalls: ReadonlySet<string> | undefined): {
  rows: ShellMessage[]; operation: ProjectedOperation; head: ConversationProjection['committedHead'];
} {
  const id = frames[0].operation_id;
  const acceptedFrame = frames.find((frame) => frame.schema_version === 'gormlin.message.accepted.v1');
  const resultFrame = frames.find((frame) => frame.schema_version === 'gormlin.message.result.v1');
  const errorFrame = frames.find((frame) => frame.schema_version === 'gormlin.message.error.v1');
  const orphanReleasedFrame = frames.find((frame) => frame.schema_version === Schema.OrphanReleased);
  const nativeAbandonedFrame = frames.find((frame) => frame.schema_version === Schema.NativeOrphanAbandoned);
  const nativeEvidence = nativeAbandonedFrame === undefined ? null : nativeAbandonEvidence(nativeAbandonedFrame, id);
  const accepted = acceptedFrame === undefined ? {} : payload(acceptedFrame);
  const chronology = frameChronology(frames, id);
  const result = resultFrame === undefined ? null : payload(resultFrame);
  const computerUse = observedComputerCalls !== undefined || hasComputerUseWork(result?.response, result?.working_turns);
  const state = orphanReleasedFrame !== undefined || nativeAbandonedFrame !== undefined ? 'interrupted'
    : result === null ? (errorFrame === undefined ? 'pending' : 'failed') : terminalState(result.outcome);
  const headID = string(result?.conversation_head_id); const generation = result?.conversation_generation;
  const committedHead = result !== null && (state === 'completed' || result.partial_committed === true)
    && headID !== '' && typeof generation === 'number' ? { head_id: headID, generation } : null;
  const operation: ProjectedOperation = {
    operationId: id, state, commandId: string(accepted.command_id),
    bindingId: string(object(accepted.selected_binding).model_binding_id),
  };
  const rows = accepted.state === 'accepted' ? stableRows(inboxInputRows(accepted.inbox_items, accepted.input, contentRows, chronology.provenance), `frame-${id}-user`, chronology) : [];
  if (result !== null && (state === 'completed' || result.partial_committed === true)) {
    const presentation = computerUsePresentation(workingResponseContent(result.working_turns) ?? result.response,
      result.working_turns, result.final_assistant_report, state, computerUse, observedComputerCalls);
    const response = responseRows(presentation.content, id);
    if (computerUse) rows.push(...stableRows(missingInboxFrameRows(frames, [...rows, ...response]), `frame-${id}-controls`, chronology));
    rows.push(...stableRows(response.length > 0 ? response : state === 'completed' && !computerUse
      ? [outcomeRow('completed', 'Completed with no response content.')] : [], `frame-${id}-answer`, chronology));
    rows.push(...stableRows(contextNoticeRows(frames), `frame-${id}-context`, chronology));
    if (state !== 'completed') {
      const error = typedErrorOf(result);
      const detail = error === null ? `Terminal outcome: ${state}.`
        : `Terminal outcome: ${state}. ${error.code}${error.message === '' ? '' : `: ${error.message}`}`;
      rows.push(...stableRows([outcomeRow(state, detail, false, error ?? undefined)], `frame-${id}-outcome`, chronology));
    }
    return { rows, operation, head: committedHead };
  }

  const partial: ShellMessage[] = [];
  let assistant: number | null = null;
  const tools = new Map<string, number>();
  const hiddenToolIDs = new Set<string>();
  const assistantIndex = (): number => {
    if (assistant === null) { assistant = partial.length; partial.push(pendingAssistantRow()); }
    return assistant;
  };
  for (const frame of frames) {
    if (frame.schema_version === 'gormlin.conversation.inbox.changed.v1') {
      const item = payload(frame).item as InboxItem | undefined;
      if (item) { appendInboxFrame(partial, item); assistant = null; }
      continue;
    }
    const notice = frame.schema_version === CONTEXT_NOTICE_SCHEMA ? contextNoticeRow(frame) : null;
    if (notice !== null) { partial.push(notice); assistant = null; continue; }
    if (frame.schema_version !== 'gormlin.message.stream.v1') continue;
    const event = payload(frame);
    const delta = object(event.delta);
    const type = string(event.event_type);
    if (type === 'content.delta' || type === 'reasoning.delta') {
      if (computerUse) continue;
      const index = assistantIndex();
      for (const part of streamTextDeltas(event, type)) {
        if (type === 'content.delta') {
          if (part.text === '') {
            if (part.phase !== undefined) partial[index] = observeProviderTextPhase(partial[index], part.itemId, part.phase);
          } else partial[index] = appendProviderTextDelta(partial[index], part.text, part.itemId, part.phase);
        } else if (part.text !== '') partial[index] = appendThinkingDelta(partial[index], part.text);
      }
      if (type === 'content.delta') partial[index] = withGeneratedImages(partial[index], delta);
    } else if (type === 'tool.started') {
      const toolID = string(delta.tool_call_id);
      if (toolID === '') continue;
      if (hiddenToolIDs.has(toolID)) continue;
      const name = string(delta.name) || 'unknown tool';
      if (isComputerUseTool(name)) { hiddenToolIDs.add(toolID); continue; }
      if (mergeLiveToolCallStart(partial, tools, toolID, {
        name, arguments: delta.arguments, action: string(delta.action), target: string(delta.target),
      })) continue;
      tools.set(toolID, partial.length);
      partial.push(liveToolCallRow(toolID, name, delta.arguments, delta.status === true, string(delta.action), string(delta.target)));
      assistant = null;
    } else if (type === 'tool.progress') {
      const toolID = string(delta.tool_call_id); const index = tools.get(toolID);
      if (hiddenToolIDs.has(toolID)) continue;
      if (index !== undefined) partial[index] = withLiveToolCallNote(partial[index], toolID, string(delta.note));
    } else if (type === 'tool.completed') {
      const toolID = string(delta.tool_call_id);
      if (toolID === '') continue;
      if (hiddenToolIDs.has(toolID) || isComputerUseTool(string(delta.name))) continue;
      let index = tools.get(toolID);
      if (index === undefined) {
        index = partial.length; tools.set(toolID, index);
        partial.push(liveToolCallRow(toolID, 'unknown tool (missing start)', undefined));
        assistant = null;
      }
      const error = typedErrorOf(delta.error);
      const observedContent = delta.result ?? object(delta.error).content;
      const duration = typeof delta.duration_ms === 'number' ? delta.duration_ms : undefined;
      partial[index] = withLiveToolCallOutcome(partial[index], toolID, {
        status: error === null ? 'done' : 'error',
        result: error === null && delta.result != null ? contentText(delta.result) : undefined,
        errorMessage: error?.message, durationMs: duration,
        blocks: observedContent != null ? resultBlocks(observedContent) : [],
        resultMetadata: resultMetadata(delta),
        originalResult: originalResultRef(delta),
        structuredContent: structuredResultContent(delta),
        navigationReceipt: error === null ? browserNavigationReceipt(delta.result) : undefined,
      });
    }
  }
  // A provider stream can complete before the host starts or finishes its
  // tools. Only the enclosing operation's durable terminal record ends them.
  const turnEnded = orphanReleasedFrame !== undefined || nativeAbandonedFrame !== undefined || result !== null || errorFrame !== undefined;
  if (turnEnded || !activeHostOperations.has(id)) {
    for (const [toolID, index] of tools) {
      const running = partial[index].segments.some((segment) => segment.kind === 'tool-call'
        && segment.toolCall.kind === 'live-tool-call' && segment.toolCall.status === 'running');
      if (running) partial[index] = withLiveToolCallOutcome(partial[index], toolID, {
        status: 'unobserved', note: turnEnded
          ? 'Tool incomplete: no tool result was observed before the enclosing turn ended.'
          : 'Saved tool start; current tool state has not been confirmed by this host.',
      });
    }
  }
  rows.push(...stableRows(partial, `frame-${id}-partial`, chronology));
  const error = typedErrorOf(result?.error == null ? (errorFrame === undefined ? undefined : payload(errorFrame)) : result);
  if (nativeAbandonedFrame !== undefined && nativeEvidence?.valid === true) {
    const native = nativeEvidence.payload;
    const localOutcome = string(native.outcome);
    const remoteOutcome = string(native.remote_outcome);
    rows.push(...stableRows([outcomeRow('interrupted', `Local request abandoned (${localOutcome}); remote outcome remains ${remoteOutcome}. The original request was not sent again.`)], `frame-${id}-native-orphan-abandon`, chronology));
  } else if (nativeAbandonedFrame !== undefined) {
    rows.push(...stableRows([outcomeRow('interrupted', 'Native abandonment evidence is retained but its identity or outcome could not be validated. Local disposition and resend status remain unknown.')], `frame-${id}-native-orphan-unrecognized`, chronology));
  } else if (orphanReleasedFrame !== undefined) {
    rows.push(...stableRows([outcomeRow('interrupted', 'Hold released; remote outcome remains unobserved. Original request was not sent again.')], `frame-${id}-orphan-release`, chronology));
  } else if (state === 'held') {
    const errorDetail = error === null ? '' : ` (${error.code}${error.message === '' ? '' : `: ${error.message}`})`;
    const detail = error?.code === 'ERR-REQUEST-LIMIT'
      ? `The next request was not sent because the limit was reached.${errorDetail}`
      : error?.code === 'ERR-POLICY-UNAVAILABLE'
        ? `The next request was not sent because request policy could not be checked.${errorDetail}`
        : error === null
          ? 'The next request was not sent because request policy held it.'
          : `The next request was not sent.${errorDetail}`;
    rows.push(...stableRows([outcomeRow('held', detail, false, error ?? undefined)], `frame-${id}-hold`, chronology));
  } else {
    if (state === 'cancelled' && result !== null) {
      const detail = error === null
        ? `Terminal outcome: ${state}.`
        : `${error.code}${error.message === '' ? '' : `: ${error.message}`}`;
      rows.push(...stableRows([outcomeRow(state, detail)], `frame-${id}-outcome`, chronology));
    } else if (error !== null) rows.push(...stableRows([typedErrorRow(error.code, error.message, error.causeType, error.cause, error.references)], `frame-${id}-error`, chronology));
    else if (result !== null) rows.push(...stableRows([outcomeRow(state, `Terminal outcome: ${state}.`)], `frame-${id}-outcome`, chronology));
  }
  return { rows, operation, head: committedHead };
}

/** One projection for live delivery, replay and hydration. Callers retain an
 * immutable transcript baseline and a deduped, ordered frame log, buffering
 * sequence gaps before this function. No paid work or external state here. */
export function projectConversationFrames(
  baseMessages: readonly ShellMessage[], orderedFrames: readonly ConversationFrame[],
  activeHostOperations: ReadonlySet<string> = new Set(),
): ConversationProjection {
  const byOperation = new Map<string, ConversationFrame[]>();
  const seen = new Set<string>();
  for (const frame of orderedFrames) {
    if (seen.has(frame.frame_id)) continue;
    seen.add(frame.frame_id);
    // Work input and child results retain sequence/ack coverage without
    // becoming a provider turn or a held composer operation.
    if (frame.schema_version === 'gormlin.conversation.work-queued.v1' ||
        frame.schema_version === 'gormlin.conversation.child-result.v1') continue;
    const frames = byOperation.get(frame.operation_id) ?? [];
    frames.push(frame); byOperation.set(frame.operation_id, frames);
  }
  const retained: ShellMessage[] = []; const operations: ProjectedOperation[] = [];
  const computerUseOperations = computerUseFrameScopes(orderedFrames);
  let committedHead: ConversationProjection['committedHead'] = null;
  for (const frames of byOperation.values()) {
    const projected = operationRows(frames, activeHostOperations, computerUseOperations.get(frames[0].operation_id));
    retained.push(...projected.rows); operations.push(projected.operation);
    if (projected.head !== null && (committedHead === null || projected.head.generation > committedHead.generation)) committedHead = projected.head;
  }
  const historical = new Set<string>();
  let laterCompleted = false;
  for (let index = operations.length - 1; index >= 0; index--) {
    const operation = operations[index];
    const chronology = retained.find((row) => row.chronology?.operationId === operation.operationId)?.chronology;
    if (operation.state === 'failed' && (laterCompleted || hasLaterCompletedBaseline(baseMessages, chronology?.generation))) historical.add(operation.operationId);
    if (operation.state === 'completed') laterCompleted = true;
  }
  const presented = retained.map((row) => historical.has(row.chronology?.operationId ?? '') ? historicalFailure(row) : row);
  // Durable partial rows already occupy their operation's baseline position.
  // Attach terminal evidence there by operation identity; only unmatched
  // frames use retained chronology to merge against the saved transcript.
  const baseline = laterCompleted ? baseMessages.map(historicalFailure) : baseMessages;
  const joined = joinCommittedEvidence(baseline, presented);
  return { messages: mergeChronologyGroups(joined.baseline, joined.unmatched), operations, committedHead };
}
