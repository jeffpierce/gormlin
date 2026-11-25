import type { ConversationHistoryPage } from '../bridge/generated/conversation.gen';
import { entryRows } from './transcriptCanonical';
import type { ToolResultBlock } from './transcriptModel';

/** Where a shortened tool result came from: the saved-history item that carried it. */
export interface HistoryResultRef {
  readonly conversationId: string;
  readonly entryId: string;
}

export interface FullToolResult {
  readonly blocks?: readonly ToolResultBlock[];
  readonly result?: string;
  readonly errorMessage?: string;
}

type ReadHistoryItem = (ref: HistoryResultRef) => Promise<ConversationHistoryPage>;

let readItem: ReadHistoryItem | null = null;

/** The host connection installs how one saved-history item is read back whole (useConversationJournal). */
export function installHistoryItemReader(read: ReadHistoryItem): () => void {
  readItem = read;
  return () => { if (readItem === read) readItem = null; };
}

/** The host marks a result it shortened in its metadata (history_truncated). */
export function isHistoryTruncated(metadata: unknown): boolean {
  return typeof metadata === 'object' && metadata !== null && !Array.isArray(metadata)
    && 'history_truncated' in (metadata as Record<string, unknown>);
}

/** Reads the item back with every tool result in full and returns the one tool call's result. */
export async function loadFullToolResult(ref: HistoryResultRef, toolCallId: string): Promise<FullToolResult> {
  if (readItem === null) throw new Error('history item reader is not installed');
  const page = await readItem(ref);
  for (const row of entryRows(page.items.flatMap((item) => item.entries ?? []))) {
    for (const segment of row.segments) {
      if (segment.kind !== 'tool-call' || segment.toolCall.kind !== 'live-tool-call' || segment.toolCall.toolCallId !== toolCallId) continue;
      const { blocks, result, errorMessage } = segment.toolCall;
      return { blocks, result, errorMessage };
    }
  }
  throw new Error('the tool call is not in the saved history item');
}
