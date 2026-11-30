import type { ConversationFrame } from '../bridge/generated/conversation.gen';

function sameValue(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (a === null || b === null || typeof a !== 'object' || typeof b !== 'object') return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  const left = Object.keys(a), right = Object.keys(b);
  return left.length === right.length && left.every((key) => Object.prototype.hasOwnProperty.call(b, key)
    && sameValue((a as Record<string, unknown>)[key], (b as Record<string, unknown>)[key]));
}

/** A replayed durable frame is unchanged only when its full wire content matches. */
export function sameConversationFrame(a: ConversationFrame, b: ConversationFrame): boolean {
  return a.frame_id === b.frame_id && sameValue(a, b);
}
