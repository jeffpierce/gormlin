import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';

/** "3 hr ago" style age of an RFC3339 instant, against `now`. */
export function relativeAge(value: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - Date.parse(value)) / 1000));
  if (seconds < 60) return 'just now';
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ago`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} hr ago`;
  return `${Math.floor(seconds / 86400)} day${seconds >= 172800 ? 's' : ''} ago`;
}

/** The picker row's meta line: Main or generation, message count, last activity. */
export function conversationRowMeta(entry: ConversationCatalogEntry, now: number): string {
  const parts = [entry.is_current_agent_main ? 'Main' : `gen ${entry.generation}`,
    `${entry.message_count} msg${entry.message_count === 1 ? '' : 's'}`];
  if (entry.message_count > 0) parts.push(relativeAge(entry.updated_at, now));
  return parts.join(' · ');
}
