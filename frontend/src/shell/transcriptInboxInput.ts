import type { TranscriptProvenance, TranscriptInputItemSegment } from './Transcript';
import type { ShellMessage, ShellToolCall } from './transcriptModel';
import { reviewFeedbackContent } from './reviewFeedbackInput';

// One accepted batch is one visible input group. Its source-labelled sections
// retain the existing child-result/text/image segments, with no model rewrite.
export function inboxInputRows(batch: unknown, fallback: unknown, contentRows: (value: unknown) => ShellMessage[], provenance?: TranscriptProvenance): ShellMessage[] {
  if (!Array.isArray(batch) || batch.length === 0) {
    const noBatch = batch == null || (Array.isArray(batch) && batch.length === 0);
    const content = typeof fallback === 'object' && fallback !== null && !Array.isArray(fallback) ? fallback as Record<string, unknown> : null;
    const keys = content ? Object.keys(content) : [];
    if (noBatch && provenance?.kind === 'automated' && keys.length === 1 && keys[0] === 'blocks'
      && (content!.blocks === null || (Array.isArray(content!.blocks) && content!.blocks.length === 0))) return [];
    return contentRows(fallback);
  }
  const items = batch as Record<string, unknown>[];
  if (!items.every((item) => item && typeof item === 'object' && typeof item.item_id === 'string'
    && typeof item.origin === 'string' && item.content && typeof item.content === 'object'
    && Array.isArray((item.content as Record<string, unknown>).blocks))) return contentRows(fallback);
  if (items.length === 1 && items[0].origin === 'operator') return contentRows(reviewFeedbackContent(items[0]))
    .map((row) => ({ ...row, inboxItemIDs: [items[0].item_id as string] }));
  const segments: TranscriptInputItemSegment<ShellToolCall>[] = items.map((item) => ({
    agentSenderName: agentSenderName(item),
    kind: 'input-item', id: `input-source-${item.item_id}`, itemID: item.item_id as string, origin: item.origin as string,
    sourceRef: typeof item.source_ref === 'string' ? item.source_ref : undefined,
    transport: typeof item.transport === 'string' ? item.transport : undefined,
    editedBy: typeof item.edited_by === 'string' ? item.edited_by : undefined,
    ...('child_result' in item ? { childResult: item.child_result } : {}),
    segments: contentRows(reviewFeedbackContent(item)).flatMap((row) => row.segments).map((segment, index) => ({ ...segment, id: `inbox-${item.item_id}-${index}` })),
  }));
  return [{ id: `inbox-input-${items[0].item_id}`, role: 'user', accumulatedInput: true, inboxItemIDs: items.map((item) => item.item_id as string), segments }];
}

function agentSenderName(item: Record<string, unknown>): string | undefined {
  const message = item.agent_message;
  if (item.origin !== 'agent' || typeof message !== 'object' || message === null || !('sender_name' in message)) return undefined;
  return typeof message.sender_name === 'string' && message.sender_name.length > 0 ? message.sender_name : undefined;
}
