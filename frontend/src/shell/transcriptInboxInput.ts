import type { TranscriptProvenance, TranscriptInputItemSegment } from './Transcript';
import type { ShellMessage, ShellToolCall } from './transcriptModel';
import { reviewFeedbackContent } from './reviewFeedbackInput';

const itemPrincipal = (item: Record<string, unknown>): string | undefined => {
  const provenance = item.provenance as TranscriptProvenance | undefined;
  return typeof provenance?.principal_id === 'string' ? provenance.principal_id : undefined;
};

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
    kind: 'input-item', id: `input-source-${item.item_id}`, itemID: item.item_id as string, origin: item.origin as string,
    sourceRef: typeof item.source_ref === 'string' ? item.source_ref : undefined,
    editedBy: typeof item.edited_by === 'string' ? item.edited_by : undefined,
    principalID: item.origin === 'operator' ? itemPrincipal(item) ?? provenance?.principal_id : undefined,
    segments: contentRows(reviewFeedbackContent(item)).flatMap((row) => row.segments).map((segment, index) => ({ ...segment, id: `inbox-${item.item_id}-${index}` })),
  }));
  return [{ id: `inbox-input-${items[0].item_id}`, role: 'user', accumulatedInput: true, inboxItemIDs: items.map((item) => item.item_id as string), segments }];
}
