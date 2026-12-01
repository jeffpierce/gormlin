import type { InboxItem } from '../bridge/conversationInboxClient';
import {
  appendProviderTextDelta,
  appendThinkingDelta,
  assistantTextRow,
  contentText,
  mintRowId,
  outcomeRow,
  resultBlocks,
  resultMetadata,
  originalResultRef,
  structuredResultContent,
  browserNavigationReceipt,
  userRow,
  isComputerUseTool,
  withLiveToolCallOutcome,
  withChronology,
  type ShellMessage,
} from './transcriptModel';
import type { ToolResultBlock } from './transcriptModel';
import { appliedAgentDefinition } from './AppliedAgentInstructions';
import { inboxSegment, workingResponseContent } from './transcriptInbox';
import { inboxInputRows } from './transcriptInboxInput';
import type { TranscriptImageSegment, TranscriptChronology, TranscriptProvenance, TranscriptProvenanceKind } from './Transcript';
import { computerUsePresentation } from './computerUsePresentation';
import { generatedImageSegment } from './generatedImage';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

type ObjectValue = Record<string, unknown>;
const emptyReasoningReported = new Set<string>();
const missingImageReported = new Set<string>();
const objectValue = (value: unknown): ObjectValue | null => typeof value === 'object' && value !== null && !Array.isArray(value) ? value as ObjectValue : null;
const field = (row: ObjectValue, ...names: string[]): unknown => { for (const name of names) if (name in row) return row[name]; return undefined; };
const blocksOf = (value: unknown): readonly unknown[] => {
  const row = objectValue(value); const blocks = row === null ? undefined : field(row, 'blocks', 'Blocks');
  return Array.isArray(blocks) ? blocks : [];
};

function durableToolRow(id: string, name: string, args: unknown, status: 'done' | 'error' | 'unobserved', result?: string, errorMessage?: string, durationMs?: number, blocks?: readonly ToolResultBlock[], note?: string, action?: string, target?: string): ShellMessage {
  const rowId = mintRowId('tool');
  return { id: rowId, role: 'assistant', segments: [{ kind: 'tool-call', id: `${rowId}-tc`, toolCall: { kind: 'live-tool-call', toolCallId: id, name, arguments: args,
    ...(action === undefined ? {} : { action }), ...(target === undefined ? {} : { target }), status, result, errorMessage, durationMs, blocks, note } }] };
}

// savedToolTimes reads the host-stamped started_at / completed_at off a saved
// tool_result, so a row restored after a restart shows when its own call ran.
// Old records carry neither; those keys stay absent and the row keeps today's fallback.
function savedToolTimes(result: ObjectValue): { startedAt?: string; completedAt?: string } {
  const time = (...names: string[]): string | undefined => { const v = field(result, ...names); return typeof v === 'string' && v !== '' && !Number.isNaN(Date.parse(v)) ? v : undefined; };
  const startedAt = time('started_at', 'StartedAt'); const completedAt = time('completed_at', 'CompletedAt');
  return { ...(startedAt === undefined ? {} : { startedAt }), ...(completedAt === undefined ? {} : { completedAt }) };
}

function appendTool(message: ShellMessage, row: ShellMessage): ShellMessage {
  const segment = row.segments[0];
  return segment?.kind === 'tool-call' ? { ...message, segments: [...message.segments, segment] } : message;
}

function reportEmptyReasoning(operationID: string | undefined): void {
  if (!operationID || emptyReasoningReported.has(operationID)) return;
  if (emptyReasoningReported.size >= 128) emptyReasoningReported.delete(emptyReasoningReported.values().next().value!);
  emptyReasoningReported.add(operationID);
  reportActiveUIEvent({ level: 'debug', event: 'transcript.empty_reasoning_omitted', surface: 'chat', operation_id: operationID,
    fields: { module: 'shell.transcript', decision: 'omit', cause: 'empty_provider_reasoning' } });
}

function responseMessage(value: unknown, operationID?: string): ShellMessage | null {
  if (typeof value === 'string') return value === '' ? null : assistantTextRow(value);
  const contentBlocks = blocksOf(value);
  if (contentBlocks.length === 0) return null;
  let message: ShellMessage = { id: mintRowId('assistant'), role: 'assistant', segments: [] };
  const toolSegments = new Map<string, string>();
  const hiddenToolIDs = new Set<string>();
  for (const raw of contentBlocks) {
    const block = objectValue(raw); if (block === null) continue;
    const type = field(block, 'type', 'Type');
    if (type === 'gormlin_inbox' && Array.isArray(block.item_ids)) {
      const segment = inboxSegment({ item_id: String(block.item_ids[0]), origin: (block.origin || 'operator') as 'operator' | 'agent', source_ref: typeof block.source_ref === 'string' ? block.source_ref : undefined, transport: typeof block.transport === 'string' ? block.transport : undefined, edited_by: typeof block.edited_by === 'string' ? block.edited_by : undefined, provenance: transcriptProvenance(block.provenance), content: block.content as InboxItem['content'], ...('child_result' in block ? { child_result: block.child_result as InboxItem['child_result'] } : {}) }, String(block.delivery_state || 'preparing'));
      message = { ...message, segments: [...message.segments, { ...segment, itemIDs: block.item_ids as string[] }] }; continue;
    }
    if (type === 'text' && typeof field(block, 'text', 'Text') === 'string') {
      const phase = providerPhase(field(block, 'provider_phase', 'ProviderPhase'));
      message = appendProviderTextDelta(message, field(block, 'text', 'Text') as string,
        stringField(field(block, 'provider_item_id', 'ProviderItemID')), phase);
      continue;
    }
    if (type === 'reasoning') {
      const text = field(block, 'text', 'Text');
      if (typeof text === 'string' && text.trim() !== '') message = appendThinkingDelta(message, text);
      else reportEmptyReasoning(operationID);
      continue;
    }
    const generated = type === 'image' ? generatedImageSegment(block) : null;
    if (generated !== null) { message = { ...message, segments: [...message.segments, generated] }; continue; }
    if (type === 'image') {
      const uriValue = field(block, 'uri', 'URI'); const uri = typeof uriValue === 'string' ? uriValue : '';
      const mediaType = field(block, 'media_type', 'MediaType'); const filename = field(block, 'filename', 'Filename'); const size = field(block, 'size', 'Size');
      if (uri !== '' && typeof mediaType === 'string') {
        const segment: TranscriptImageSegment = { kind: 'image', id: mintRowId('image'), block: { kind: 'image', uri, mediaType, filename: typeof filename === 'string' ? filename : '', size: typeof size === 'number' ? size : null } };
        message = { ...message, segments: [...message.segments, segment] };
      } else {
        const warningKey = `${filename ?? ''}:${uri}`;
        if (!missingImageReported.has(warningKey)) {
          if (missingImageReported.size >= 128) missingImageReported.delete(missingImageReported.values().next().value!);
          missingImageReported.add(warningKey);
          reportActiveUIEvent({ level: 'debug', event: 'transcript.image_block_missing_fields', surface: 'chat',
            fields: { module: 'shell.transcript', decision: 'show_placeholder', cause: 'missing_name_or_address' } });
        }
        message = { ...message, segments: [...message.segments, { kind: 'text', id: mintRowId('image-missing'), text: 'image block missing its name or address' }] };
      }
      continue;
    }
    if (type === 'tool_use') {
      const call = objectValue(field(block, 'tool_call', 'ToolCall')); const id = call === null ? '' : String(field(call, 'id', 'ID') ?? '');
      if (id === '') continue;
      const nameValue = field(call!, 'name', 'Name'); const name = typeof nameValue === 'string' && nameValue !== '' ? nameValue : 'unknown tool';
      if (isComputerUseTool(name)) { hiddenToolIDs.add(id); continue; }
      const row = durableToolRow(id, name, field(call!, 'arguments', 'Arguments'), 'unobserved', undefined, undefined, undefined, undefined, 'No observed tool result.', stringField(field(call!, 'action', 'Action')), stringField(field(call!, 'target', 'Target')));
      const segment = row.segments[0]; if (segment?.kind === 'tool-call') toolSegments.set(id, segment.id);
      message = appendTool(message, row); continue;
    }
    if (type === 'tool_result') {
      const result = objectValue(field(block, 'tool_result', 'ToolResult')); const id = result === null ? '' : String(field(result, 'tool_call_id', 'ToolCallID') ?? '');
      if (id === '') continue;
      if (hiddenToolIDs.has(id)) continue;
      const content = field(result!, 'content', 'Content'); const isError = field(result!, 'is_error', 'IsError') === true;
      const durationRaw = field(result!, 'duration_ms', 'DurationMS'); const durationMs = typeof durationRaw === 'number' && Number.isFinite(durationRaw) && durationRaw >= 0 ? durationRaw : undefined;
  const patch = { status: isError ? 'error' as const : 'done' as const, result: isError ? undefined : contentText(content), errorMessage: isError ? contentText(content) : undefined, durationMs, ...savedToolTimes(result!), blocks: resultBlocks(content), navigationReceipt: isError ? undefined : browserNavigationReceipt(content), resultMetadata: resultMetadata(result), originalResult: originalResultRef(result), structuredContent: structuredResultContent(result), note: undefined };
      if (toolSegments.has(id)) message = withLiveToolCallOutcome(message, id, patch);
      else {
        const missing = durableToolRow(id, 'unknown tool (missing start)', undefined, patch.status);
        message = appendTool(message, withLiveToolCallOutcome(missing, id, { ...patch, note: 'Completion observed without tool.started.' }));
      }
    }
  }
  return message.segments.length === 0 ? null : message;
}

function stringField(value: unknown): string { return typeof value === 'string' ? value : ''; }
function providerPhase(value: unknown): 'commentary' | 'partial_answer' | 'final_answer' | undefined {
  return value === 'commentary' || value === 'partial_answer' || value === 'final_answer' ? value : undefined;
}

function entryField(entry: ObjectValue, pascal: string, snake: string): unknown { return pascal in entry ? entry[pascal] : entry[snake]; }

// transcriptProvenance reads who sent an input. Heartbeat and automated work
// stamp themselves; everything else is the operator.
export function transcriptProvenance(value: unknown): TranscriptProvenance {
  const row = value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {};
  const text = (name: string): string | undefined => typeof row[name] === 'string' && row[name] !== '' ? row[name] as string : undefined;
  const kind: TranscriptProvenanceKind = row.kind === 'heartbeat' || row.kind === 'automated' ? row.kind : 'human';
  return { kind, transport: text('transport'), producer_kind: text('producer_kind'), producer_resource_id: text('producer_resource_id'), work_origin_id: text('work_origin_id'), standing_agent_id: text('standing_agent_id'), conversation_id: text('conversation_id') };
}

export function contentRows(value: unknown): ShellMessage[] {
  const blocks = blocksOf(value); if (blocks.length === 0) { const text = contentText(value); return text === '' ? [] : [userRow(text)]; }
  let message: ShellMessage = { id: mintRowId('user'), role: 'user', segments: [] };
  for (const raw of blocks) {
    const block = objectValue(raw); if (block === null) continue;
    const type = field(block, 'type', 'Type');
    // Each stored text block stays its own segment: a provenance line and the
    // item it labels (a child-result observation) render separately, so the
    // item can still be drawn as itself.
    if ((type === 'text' || type === 'reasoning') && typeof field(block, 'text', 'Text') === 'string')
      message = { ...message, segments: [...message.segments, { kind: 'text', id: mintRowId('text'), text: field(block, 'text', 'Text') as string }] };
    if (type === 'document' && typeof field(block, 'uri', 'URI') === 'string' && typeof field(block, 'media_type', 'MediaType') === 'string') {
      const uri = field(block, 'uri', 'URI') as string; const filename = field(block, 'filename', 'Filename'); const size = field(block, 'size', 'Size');
      if (uri !== '' && typeof filename === 'string') message = { ...message, segments: [...message.segments, { kind: 'file', id: mintRowId('file'),
        block: { kind: 'document' as const, uri, mediaType: field(block, 'media_type', 'MediaType') as string, filename, size: typeof size === 'number' ? size : null } }] };
    }
    if (type === 'image') {
      const uriValue = field(block, 'uri', 'URI'); const uri = typeof uriValue === 'string' ? uriValue : '';
      const mediaType = field(block, 'media_type', 'MediaType'); const filename = field(block, 'filename', 'Filename'); const size = field(block, 'size', 'Size');
      if (uri !== '' && typeof mediaType === 'string') message = { ...message, segments: [...message.segments, { kind: 'image', id: mintRowId('image'), block: { kind: 'image', uri, mediaType, filename: typeof filename === 'string' ? filename : '', size: typeof size === 'number' ? size : null } }] };
      else {
        const warningKey = `${typeof filename === 'string' ? filename : ''}:${uri}`;
        if (!missingImageReported.has(warningKey)) {
          if (missingImageReported.size >= 128) missingImageReported.delete(missingImageReported.values().next().value!);
          missingImageReported.add(warningKey);
          reportActiveUIEvent({ level: 'debug', event: 'transcript.image_block_missing_fields', surface: 'chat',
            fields: { module: 'shell.transcript', decision: 'show_placeholder', cause: 'missing_name_or_address' } });
        }
        message = { ...message, segments: [...message.segments, { kind: 'text', id: mintRowId('image-missing'), text: 'image block missing its name or address' }] };
      }
    }
  }
  return message.segments.length === 0 ? [] : [message];
}

function entryChronology(entry: ObjectValue, index: number): TranscriptChronology {
  const messageID = entryField(entry, 'MessageID', 'message_id');
  const operationID = entryField(entry, 'OperationID', 'operation_id');
  const generation = entryField(entry, 'ConversationGeneration', 'conversation_generation');
  const createdAt = entryField(entry, 'CreatedAt', 'created_at');
  const acceptedAt = entryField(entry, 'AcceptedAt', 'accepted_at');
  const provenance = transcriptProvenance(entryField(entry, 'Provenance', 'provenance'));
  return { groupId: `baseline:${typeof messageID === 'string' && messageID !== '' ? messageID : index}`,
    createdAt: typeof acceptedAt === 'string' && acceptedAt !== '' ? acceptedAt : typeof createdAt === 'string' ? createdAt : '',
    generation: typeof generation === 'number' && Number.isFinite(generation) ? generation : undefined,
    source: 'baseline', hostMessageId: typeof messageID === 'string' && messageID !== '' ? messageID : undefined, provenance,
    operationId: typeof operationID === 'string' && operationID !== '' ? operationID : undefined,
    agentDefinition: appliedAgentDefinition(entryField(entry, 'AgentDefinition', 'accepted_agent_definition')) };
}

export function responseRows(value: unknown, operationID?: string): ShellMessage[] {
  const row = responseMessage(value, operationID); return row === null ? [] : [row];
}

export function entryRows(entries: readonly unknown[], computerUseOperations: ReadonlyMap<string, ReadonlySet<string>> = new Map()): ShellMessage[] {
  const rows: ShellMessage[] = [];
  const historicalFailures = new Set<number>();
  let laterCompleted = false;
  for (let index = entries.length - 1; index >= 0; index--) {
    const entry = objectValue(entries[index]);
    const outcome = entry === null ? undefined : entryField(entry, 'Outcome', 'outcome');
    if (outcome === 'failed' && laterCompleted) historicalFailures.add(index);
    if (outcome === 'completed') laterCompleted = true;
  }
  entries.forEach((raw, index) => {
    const entry = objectValue(raw); if (entry === null) return;
    const chronology = entryChronology(entry, index);
    const outcome = entryField(entry, 'Outcome', 'outcome');
    rows.push(...inboxInputRows(entryField(entry, 'InboxItems', 'inbox_items'), entryField(entry, 'Input', 'input'), contentRows, chronology.provenance)
      .map((row) => withChronology(outcome === 'failed' ? { ...row, failed: true } : row, chronology)));
    const working = entryField(entry, 'WorkingTurns', 'working_turns');
    const presentation = computerUsePresentation(workingResponseContent(working) ?? entryField(entry, 'Response', 'response'), working,
      entryField(entry, 'FinalAssistantReport', 'final_assistant_report'), outcome, computerUseOperations.has(chronology.operationId ?? ''), computerUseOperations.get(chronology.operationId ?? ''));
    rows.push(...responseRows(presentation.content, chronology.operationId).map((row) => withChronology(row, chronology)));
    if (typeof outcome === 'string' && outcome !== '' && outcome !== 'completed') rows.push(withChronology(outcomeRow(outcome, `durable outcome: ${outcome}`, historicalFailures.has(index)), chronology));
  });
  return rows;
}
