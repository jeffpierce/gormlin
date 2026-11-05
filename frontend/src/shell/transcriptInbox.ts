import type { InboxItem } from '../bridge/conversationInboxClient';
import { resultBlocks, type ShellMessage } from './transcriptModel';
import type { ToolResultFileBlock, TranscriptInboxSegment } from './Transcript';
import type { ConversationFrame } from '../bridge/generated/conversation.gen';
import { reviewFeedbackText } from './reviewFeedbackInput';

const object = (value: unknown): Record<string, unknown> => value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {};

export function inboxSegment(item: Pick<InboxItem, 'item_id' | 'origin' | 'source_ref' | 'transport' | 'edited_by' | 'content' | 'provenance' | 'child_result'>, deliveryState = 'delivered'): TranscriptInboxSegment {
  return { kind: 'inbox', id: `inbox-${item.item_id}`, itemIDs: [item.item_id], origin: item.origin, sourceRef: item.source_ref, transport: item.transport, editedBy: item.edited_by,
    ...('child_result' in item ? { childResult: item.child_result } : {}),
    text: reviewFeedbackText(item) ?? item.content.blocks.filter((block) => block.type === 'text').map((block) => block.text).join('\n'),
    images: resultBlocks(item.content).filter((block) => block.kind === 'image'),
    files: resultBlocks(item.content).filter((block): block is ToolResultFileBlock => block.kind === 'document'), deliveryState };
}

// Produce the assistant response in journal order. Corrections are host-owned
// inline segments; user tool results remain paired with their assistant calls.
export function workingResponseContent(value: unknown): { blocks: unknown[] } | null {
  const working = object(value); if (!Array.isArray(working.turns)) return null;
  const blocks: unknown[] = [];
  for (const raw of working.turns) {
    const turn = object(raw); if (turn.sequence === 0) continue;
    const content = object(turn.content); if (!Array.isArray(content.blocks)) continue;
    const links = Array.isArray(turn.control_links) ? turn.control_links.map(object) : [];
    const inbox = links.filter((link) => typeof link.inbox_item_id === 'string');
    if (inbox.length) {
      for (const link of inbox) {
        const start = typeof link.inbox_block_start === 'number' ? link.inbox_block_start : 0;
        const count = typeof link.inbox_block_count === 'number' ? link.inbox_block_count : content.blocks.length;
        blocks.push({ type: 'gormlin_inbox', item_ids: [link.inbox_item_id], origin: link.inbox_origin || 'operator', source_ref: link.inbox_source_ref, ...('inbox_child_result' in link ? { child_result: link.inbox_child_result } : {}), transport: link.inbox_transport, edited_by: link.inbox_edited_by, provenance: link.inbox_provenance,
          delivery_state: link.inbox_delivery_state || 'preparing', content: { blocks: content.blocks.slice(start, start + count) } });
      }
    }
    else blocks.push(...content.blocks);
  }
  return blocks.length ? { blocks } : null;
}

export function appendInboxFrame(partial: ShellMessage[], item: InboxItem): void {
  if (item.state !== 'delivered' || item.boundary !== 'tool_round') return;
  const segment = inboxSegment(item);
  partial.push({ id: segment.id, role: 'assistant', segments: [segment] });
}

/** Preserve delivered control inputs absent from older canonical expansions.
 * Item identity, never its text, determines whether a control is represented. */
export function missingInboxFrameRows(frames: readonly ConversationFrame[], canonical: readonly ShellMessage[]): ShellMessage[] {
  const seen = new Set(canonical.flatMap((row) => row.segments.flatMap((segment) => segment.kind === 'inbox' ? segment.itemIDs : [])));
  const rows: ShellMessage[] = [];
  for (const frame of frames) {
    if (frame.schema_version !== 'gormlin.conversation.inbox.changed.v1') continue;
    const outer = object(frame.payload); const item = object(outer.payload ?? outer).item as InboxItem | undefined;
    if (!item || seen.has(item.item_id)) continue;
    const count = rows.length;
    appendInboxFrame(rows, item);
    if (rows.length > count) seen.add(item.item_id);
  }
  return rows;
}
