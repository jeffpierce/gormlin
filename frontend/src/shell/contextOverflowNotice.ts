import type { ConversationFrame } from '../bridge/generated/conversation.gen';
import { outcomeRow, palaceContextNoticeRow, type ShellMessage } from './transcriptModel';

/** Context notices (compacted to fit, reply cut at the context window) are
 * durable conversation notices (conversationNotices.ts), which survive reload.
 * The host writes this operation frame only as a fallback when the durable
 * notice cannot be recorded (internal/message/context_overflow_notice.go); it
 * shows in the live view and is not kept by hydration. Its message is
 * host-authored text with numbers only. */
export const CONTEXT_NOTICE_SCHEMA = 'gormlin.message.context_notice.v1';

const record = (value: unknown): Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : {};

export function contextNoticeRow(frame: ConversationFrame): ShellMessage | null {
  if (frame.schema_version !== CONTEXT_NOTICE_SCHEMA) return null;
  const outer = record(frame.payload);
  const value = outer.payload === undefined ? outer : record(outer.payload);
  const message = typeof value.message === 'string' ? value.message.trim() : '';
  if (message === '' || message.length > 600) return null;
  if (value.code === 'palace_whiff_incomplete') return palaceContextNoticeRow(message);
  return outcomeRow(value.code === 'context_window_reached' ? 'failed' : 'completed', message);
}

export function contextNoticeRows(frames: readonly ConversationFrame[]): ShellMessage[] {
  return frames.flatMap((frame) => {
    const row = contextNoticeRow(frame);
    return row === null ? [] : [row];
  });
}
