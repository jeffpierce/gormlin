import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';

/** "3 hr ago" style age of an RFC3339 instant, against `now`. */
export function relativeAge(value: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - Date.parse(value)) / 1000));
  if (seconds < 60) return 'just now';
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ago`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} hr ago`;
  return `${Math.floor(seconds / 86400)} day${seconds >= 172800 ? 's' : ''} ago`;
}

/** The picker row's meta line: a Main marker, message count, last activity. The generation number is a detail, not a label (conversationRowDetail). */
export function conversationRowMeta(entry: ConversationCatalogEntry, now: number): string {
  const parts = entry.is_current_agent_main ? ['Main'] : [];
  parts.push(`${entry.message_count} message${entry.message_count === 1 ? '' : 's'}`);
  if (entry.message_count > 0) parts.push(relativeAge(entry.updated_at, now));
  return parts.join(' · ');
}

/** Hover text for the meta line, where the generation lives. */
export function conversationRowDetail(entry: ConversationCatalogEntry): string {
  return `${entry.is_current_agent_main ? 'The Main conversation of its agent. ' : ''}Generation ${entry.generation} of this conversation's line.`;
}
